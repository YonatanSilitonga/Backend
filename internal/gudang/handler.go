package gudang

// Handler muatan gudang (koor gudang): mirror alur kapten (input_kapten +
// konfirmasi_penjemputan) dengan cakupan id_gudang. V1 dikhususkan untuk
// Gudang Outgoing — gudang di-resolve server-side, tanpa klaim JWT tambahan.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v4"

	"backend/internal/eventbus"
	appMiddleware "backend/internal/pkg/middleware"
	"backend/internal/pkg/response"
	"backend/internal/pkg/timeutil"
)

// jktGatewayExistsSQL memastikan ritase (alias r) menuju gateway akhir JKT.
// Sumber utama r.id_drop_point; fallback stop drop_point dengan urutan terakhir.
const jktGatewayExistsSQL = `EXISTS (
	SELECT 1
	FROM drop_point dp
	WHERE dp.id_drop_point = COALESCE(
		r.id_drop_point,
		(
			SELECT rs_dp.id_drop_point
			FROM ritase_stop rs_dp
			WHERE rs_dp.id_ritase = r.id_ritase
			  AND rs_dp.id_drop_point IS NOT NULL
			ORDER BY rs_dp.urutan DESC, rs_dp.id_stop DESC
			LIMIT 1
		)
	)
	  AND (
		LOWER(COALESCE(dp.kode_dp, '')) LIKE '%jkt%'
		OR LOWER(COALESCE(dp.nama_drop_point, '')) LIKE '%jkt%'
	  )
)`

type Handler struct {
	DB  *pgxpool.Pool
	bus *eventbus.Bus
}

func NewHandler(db *pgxpool.Pool, bus *eventbus.Bus) *Handler {
	return &Handler{DB: db, bus: bus}
}

// resolveOutgoingGudang mengembalikan Gudang Outgoing (dinamis by tipe/nama).
func (h *Handler) resolveOutgoingGudang(ctx context.Context) (id int64, nama string, err error) {
	err = h.DB.QueryRow(ctx, `
		SELECT id_gudang, nama_gudang FROM gudang
		WHERE LOWER(tipe) = 'outgoing' OR LOWER(nama_gudang) LIKE '%outgoing%'
		ORDER BY id_gudang ASC LIMIT 1
	`).Scan(&id, &nama)
	return id, nama, err
}

// GudangMuatanInputRequest adalah body input muatan oleh koor gudang.
// Mirror KaptenCargoInputRequest (field jumlah identik agar UX konsisten).
type GudangMuatanInputRequest struct {
	IDRitase    int64  `json:"id_ritase"`    // driver/ritase pemuat, wajib
	IDStop      int64  `json:"id_stop"`      // titik muat Gudang Outgoing, wajib
	JenisRitase string `json:"jenis_ritase"` // default 'outgoing'
	RitaseKe    int    `json:"ritase_ke"`    // 1..4, diturunkan dari id_ritase
	Catatan     string `json:"catatan"`
	JumlahAWB   int    `json:"jumlah_awb"`
	KoliJKT     int    `json:"koli_jkt"`
	KoliSEG     int    `json:"koli_seg"`
	KoliBTN     int    `json:"koli_btn"`
	EcerJKT     int    `json:"ecer_jkt"`
	EcerSEG     int    `json:"ecer_seg"`
	EcerBTN     int    `json:"ecer_btn"`
	KoliHVJKT   int    `json:"koli_hv_jkt"`
	KoliHVSEG   int    `json:"koli_hv_seg"`
	KoliHVBTN   int    `json:"koli_hv_btn"`
	EcerHVJKT   int    `json:"ecer_hv_jkt"`
	EcerHVSEG   int    `json:"ecer_hv_seg"`
	EcerHVBTN   int    `json:"ecer_hv_btn"`
	AwbHvJKT    int    `json:"awb_hv_jkt"`
	AwbHvSEG    int    `json:"awb_hv_seg"`
	AwbHvBTN    int    `json:"awb_hv_btn"`
	// Alias lama (kompatibilitas): menang hanya bila ketiga region masih 0.
	KoliHV int `json:"koli_hv"`
	HvAwb  int `json:"hv_awb"`
	EcerHV int `json:"ecer_hv"`
	AwbHv  int `json:"awb_hv"`
}

// normalisasiHV menggabungkan alias lama + kolom per-wilayah (mirror kapten).
func normalisasiHV(alias int, altAlias int, jkt int, seg int, btn int) (int, int, int) {
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		return v
	}
	jkt, seg, btn = clamp(jkt), clamp(seg), clamp(btn)
	if jkt == 0 && seg == 0 && btn == 0 {
		if v := clamp(alias); v > 0 {
			return v, 0, 0
		}
		if v := clamp(altAlias); v > 0 {
			return v, 0, 0
		}
	}
	return jkt, seg, btn
}

func parseTimeMinutes(s string) int {
	hour, min := 0, 0
	fmt.Sscanf(s, "%d:%d", &hour, &min)
	return hour*60 + min
}

// PostMuatanInput mencatat input muatan gudang outgoing oleh koor gudang.
// POST /api/v1/gudang-muatan/input
func (h *Handler) PostMuatanInput(c echo.Context) error {
	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, namaGudang, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	var req GudangMuatanInputRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel()

	if req.IDRitase <= 0 {
		return response.Error(c, http.StatusBadRequest, "driver/ritase wajib dipilih")
	}
	if req.IDStop <= 0 {
		return response.Error(c, http.StatusBadRequest, "titik muat wajib dipilih")
	}

	// Driver/ritase/titik muat dipilih saat input. Pastikan ritase milik gudang
	// outgoing, masih aktif, stop tepat berada di gudang outgoing, dan tujuan
	// akhirnya JKT.
	var selectedRitKe int
	var selectedJenis, selectedDriver, selectedPlat, selectedLokasi string
	err = h.DB.QueryRow(ctx, `
		SELECT r.ritase_ke, COALESCE(r.jenis_ritase, 'outgoing'),
		       COALESCE(d.nama_driver, 'Driver'), COALESCE(k.plat_nomor, '-'),
		       COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point,
		                NULLIF(rs.keterangan, ''), '')
		FROM ritase r
		JOIN driver d ON d.id_driver = r.id_driver
		JOIN kendaraan k ON k.id_kendaraan = r.id_kendaraan
		JOIN ritase_stop rs ON rs.id_ritase = r.id_ritase AND rs.id_stop = $3
		LEFT JOIN implant i ON i.id_implant = rs.id_implant
		LEFT JOIN seller s ON s.id_seller = rs.id_seller
		LEFT JOIN gudang g ON g.id_gudang = rs.id_gudang
		LEFT JOIN drop_point dp ON dp.id_drop_point = rs.id_drop_point
		WHERE r.id_ritase = $1
		  AND rs.id_gudang = $2
		  AND LOWER(COALESCE(r.status, '')) NOT IN ('selesai', 'batal', 'cancelled', 'dibatalkan')
		  AND r.tanggal = (now() AT TIME ZONE 'Asia/Jakarta')::date
		  AND LOWER(COALESCE(r.jenis_ritase, '')) = 'outgoing'
		  AND `+jktGatewayExistsSQL+`
	`, req.IDRitase, idGudang, req.IDStop).Scan(&selectedRitKe, &selectedJenis, &selectedDriver, &selectedPlat, &selectedLokasi)
	if err != nil {
		log.Printf("[Gudang] driver/ritase/stop tidak valid id=%d stop=%d gudang=%d: %v", req.IDRitase, req.IDStop, idGudang, err)
		return response.Error(c, http.StatusBadRequest, "driver/ritase/titik muat tidak valid untuk gudang outgoing tujuan JKT")
	}
	if selectedLokasi == "" {
		selectedLokasi = namaGudang
	}
	req.JenisRitase = selectedJenis
	req.RitaseKe = selectedRitKe

	// Validasi window jadwal (mirror kapten): input hanya dalam jam ritase.
	var jamMulai, jamSelesai string
	errJadwal := h.DB.QueryRow(ctx, `
		SELECT jam_mulai::text, jam_selesai::text
		FROM jadwal_ritase_config
		WHERE jenis = $1 AND ritase_ke = $2
	`, req.JenisRitase, req.RitaseKe).Scan(&jamMulai, &jamSelesai)

	if errJadwal == nil && jamMulai != "" && jamSelesai != "" {
		now := timeutil.NowWIB()
		if !timeutil.WithinMinutes(now, parseTimeMinutes(jamMulai), parseTimeMinutes(jamSelesai)) {
			log.Printf("[Gudang] input ditolak: waktu %02d:%02d WIB di luar window %s-%s (jenis=%s ritase_ke=%d)",
				now.Hour(), now.Minute(), jamMulai[:5], jamSelesai[:5], req.JenisRitase, req.RitaseKe)
			return response.Error(c, http.StatusBadRequest,
				fmt.Sprintf("input hanya bisa dilakukan pada jam %s - %s", jamMulai[:5], jamSelesai[:5]))
		}
	}

	clamp0 := func(v int) int {
		if v < 0 {
			return 0
		}
		return v
	}
	req.JumlahAWB = clamp0(req.JumlahAWB)
	req.KoliJKT, req.KoliSEG, req.KoliBTN = clamp0(req.KoliJKT), clamp0(req.KoliSEG), clamp0(req.KoliBTN)
	req.EcerJKT, req.EcerSEG, req.EcerBTN = clamp0(req.EcerJKT), clamp0(req.EcerSEG), clamp0(req.EcerBTN)
	hvKoliJkt, hvKoliSeg, hvKoliBtn := normalisasiHV(req.KoliHV, 0, req.KoliHVJKT, req.KoliHVSEG, req.KoliHVBTN)
	hvEcerJkt, hvEcerSeg, hvEcerBtn := normalisasiHV(req.HvAwb, req.EcerHV, req.EcerHVJKT, req.EcerHVSEG, req.EcerHVBTN)
	hvAwbJkt, hvAwbSeg, hvAwbBtn := normalisasiHV(req.AwbHv, 0, req.AwbHvJKT, req.AwbHvSEG, req.AwbHvBTN)

	var userID interface{}
	if uid, ok := c.Get(appMiddleware.CtxUserID).(int64); ok && uid > 0 {
		userID = uid
	}

	var insertedID int64
	err = h.DB.QueryRow(ctx, `
		INSERT INTO input_kapten (
			id_user, id_gudang, jenis_ritase, ritase_ke, catatan,
			jumlah_awb, koli_jkt, koli_seg, koli_btn,
			ecer_jkt, ecer_seg, ecer_btn,
			koli_hv_jkt, koli_hv_seg, koli_hv_btn,
			ecer_hv_jkt, ecer_hv_seg, ecer_hv_btn,
			awb_hv_jkt, awb_hv_seg, awb_hv_btn,
			nama_lokasi, id_ritase, id_stop
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9,
			$10, $11, $12,
			$13, $14, $15,
			$16, $17, $18,
			$19, $20, $21,
			$22, $23, $24
		)
		ON CONFLICT (id_ritase, id_stop) WHERE id_stop IS NOT NULL
		DO UPDATE SET
			jumlah_awb  = input_kapten.jumlah_awb  + EXCLUDED.jumlah_awb,
			koli_jkt    = input_kapten.koli_jkt    + EXCLUDED.koli_jkt,
			koli_seg    = input_kapten.koli_seg    + EXCLUDED.koli_seg,
			koli_btn    = input_kapten.koli_btn    + EXCLUDED.koli_btn,
			ecer_jkt    = input_kapten.ecer_jkt    + EXCLUDED.ecer_jkt,
			ecer_seg    = input_kapten.ecer_seg    + EXCLUDED.ecer_seg,
			ecer_btn    = input_kapten.ecer_btn    + EXCLUDED.ecer_btn,
			koli_hv_jkt = input_kapten.koli_hv_jkt + EXCLUDED.koli_hv_jkt,
			koli_hv_seg = input_kapten.koli_hv_seg + EXCLUDED.koli_hv_seg,
			koli_hv_btn = input_kapten.koli_hv_btn + EXCLUDED.koli_hv_btn,
			ecer_hv_jkt = input_kapten.ecer_hv_jkt + EXCLUDED.ecer_hv_jkt,
			ecer_hv_seg = input_kapten.ecer_hv_seg + EXCLUDED.ecer_hv_seg,
			ecer_hv_btn = input_kapten.ecer_hv_btn + EXCLUDED.ecer_hv_btn,
			awb_hv_jkt  = input_kapten.awb_hv_jkt  + EXCLUDED.awb_hv_jkt,
			awb_hv_seg  = input_kapten.awb_hv_seg  + EXCLUDED.awb_hv_seg,
			awb_hv_btn  = input_kapten.awb_hv_btn  + EXCLUDED.awb_hv_btn,
			catatan = CASE
				WHEN NULLIF(BTRIM(EXCLUDED.catatan), '') IS NULL
					THEN input_kapten.catatan
				WHEN NULLIF(BTRIM(input_kapten.catatan), '') IS NULL
					THEN EXCLUDED.catatan
				WHEN BTRIM(input_kapten.catatan) = BTRIM(EXCLUDED.catatan)
					THEN input_kapten.catatan
				ELSE input_kapten.catatan || '; ' || EXCLUDED.catatan
			END,
			updated_at = now()
		RETURNING id
	`, userID, idGudang, req.JenisRitase, req.RitaseKe, req.Catatan,
		req.JumlahAWB, req.KoliJKT, req.KoliSEG, req.KoliBTN,
		req.EcerJKT, req.EcerSEG, req.EcerBTN,
		hvKoliJkt, hvKoliSeg, hvKoliBtn,
		hvEcerJkt, hvEcerSeg, hvEcerBtn,
		hvAwbJkt, hvAwbSeg, hvAwbBtn,
		selectedLokasi, req.IDRitase, req.IDStop,
	).Scan(&insertedID)
	if err != nil {
		log.Printf("[Gudang] gagal insert input muatan: %v", err)
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan data muatan")
	}

	// Total akumulasi lokasi hari ini (WIB).
	var locAwb, locKoli, locEcer, locHV, locAwbHv int
	_ = h.DB.QueryRow(ctx, `
		SELECT COALESCE(SUM(jumlah_awb), 0),
		       COALESCE(SUM(koli_jkt + koli_seg + koli_btn), 0),
		       COALESCE(SUM(ecer_jkt + ecer_seg + ecer_btn), 0),
		       COALESCE(SUM(koli_hv_jkt + koli_hv_seg + koli_hv_btn + ecer_hv_jkt + ecer_hv_seg + ecer_hv_btn + awb_hv_jkt + awb_hv_seg + awb_hv_btn), 0),
		       COALESCE(SUM(awb_hv_jkt + awb_hv_seg + awb_hv_btn), 0)
		FROM input_kapten
		WHERE id_gudang = $1 AND jenis_ritase = $2 AND ritase_ke = $3
		  AND (created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
	`, idGudang, req.JenisRitase, req.RitaseKe).Scan(&locAwb, &locKoli, &locEcer, &locHV, &locAwbHv)

	h.bus.Publish("force_refresh", "gudang_muatan_input")

	return response.Created(c, map[string]interface{}{
		"id":           insertedID,
		"id_gudang":    idGudang,
		"nama_gudang":  namaGudang,
		"id_ritase":    req.IDRitase,
		"id_stop":      req.IDStop,
		"ritase_ke":    req.RitaseKe,
		"jenis_ritase": req.JenisRitase,
		"nama_driver":  selectedDriver,
		"plat_nomor":   selectedPlat,
		"total_awb":    locAwb,
		"total_koli":   locKoli,
		"total_ecer":   locEcer,
		"total_hv":     locHV,
		"total_awb_hv": locAwbHv,
	})
}

// GetPending mengambil grup input hari ini (WIB) milik gudang outgoing.
// Setiap input = satu grup, terikat ke driver/ritase yang dipilih saat input.
// GET /api/v1/gudang-muatan/pending
func (h *Handler) GetPending(c echo.Context) error {
	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, _, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	rows, err := h.DB.Query(ctx, `
		WITH stop_ctx AS (
			SELECT rs.id_stop, rs.id_ritase, rs.urutan,
			       COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point,
			                NULLIF(rs.keterangan, ''), '') AS nama_lokasi,
			       LAG(COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point,
			                    NULLIF(rs.keterangan, ''), ''))
			         OVER (PARTITION BY rs.id_ritase ORDER BY rs.urutan ASC, rs.id_stop ASC) AS nama_sebelum
			FROM ritase_stop rs
			LEFT JOIN implant i ON i.id_implant = rs.id_implant
			LEFT JOIN seller s ON s.id_seller = rs.id_seller
			LEFT JOIN gudang g ON g.id_gudang = rs.id_gudang
			LEFT JOIN drop_point dp ON dp.id_drop_point = rs.id_drop_point
			WHERE rs.id_ritase IN (
				SELECT ik0.id_ritase
				FROM input_kapten ik0
				WHERE ik0.id_gudang = $1
				  AND ik0.id_ritase IS NOT NULL
				  AND (ik0.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
			)
		),
		base AS (
			SELECT ik.id, ik.id_ritase, COALESCE(ik.id_stop, 0) AS id_stop,
			       ik.jenis_ritase, ik.ritase_ke,
			       COALESCE(ik.catatan, '') AS catatan, ik.created_at,
			       COALESCE(sc.urutan, 0) AS urutan,
			       COALESCE(sc.nama_lokasi, ik.nama_lokasi, '') AS nama_lokasi,
			       COALESCE(sc.nama_sebelum, '') AS nama_sebelum,
			       COALESCE(sc.urutan = 1, false) AS is_start,
			       COALESCE(ik.jumlah_awb, 0) AS jumlah_awb,
			       (COALESCE(ik.koli_jkt, 0) + COALESCE(ik.koli_seg, 0) + COALESCE(ik.koli_btn, 0))::int AS koli,
			       (COALESCE(ik.ecer_jkt, 0) + COALESCE(ik.ecer_seg, 0) + COALESCE(ik.ecer_btn, 0))::int AS ecer,
			       (COALESCE(ik.koli_hv_jkt, 0) + COALESCE(ik.koli_hv_seg, 0) + COALESCE(ik.koli_hv_btn, 0) +
			        COALESCE(ik.ecer_hv_jkt, 0) + COALESCE(ik.ecer_hv_seg, 0) + COALESCE(ik.ecer_hv_btn, 0) +
			        COALESCE(ik.awb_hv_jkt, 0) + COALESCE(ik.awb_hv_seg, 0) + COALESCE(ik.awb_hv_btn, 0))::int AS hv,
			       COALESCE(ik.koli_jkt, 0) AS w_kj, COALESCE(ik.koli_seg, 0) AS w_ks, COALESCE(ik.koli_btn, 0) AS w_kb,
			       COALESCE(ik.ecer_jkt, 0) AS w_ej, COALESCE(ik.ecer_seg, 0) AS w_es, COALESCE(ik.ecer_btn, 0) AS w_eb,
			       COALESCE(ik.koli_hv_jkt, 0) AS w_hkj, COALESCE(ik.ecer_hv_jkt, 0) AS w_hej,
			       ROW_NUMBER() OVER (
			         PARTITION BY ik.id_ritase
			         ORDER BY ik.created_at ASC, ik.id ASC
			       ) AS grup_ke
			FROM input_kapten ik
			LEFT JOIN stop_ctx sc ON sc.id_stop = ik.id_stop AND sc.id_ritase = ik.id_ritase
			WHERE ik.id_gudang = $1
			  AND ik.id_ritase IS NOT NULL
			  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		),
		amb AS (
			SELECT kp.id_input_kapten,
			       COALESCE(SUM(kp.jumlah_awb), 0)::int AS awb,
			       COALESCE(SUM(kp.koli_jkt + kp.koli_seg + kp.koli_btn), 0)::int AS koli,
			       COALESCE(SUM(kp.ecer_jkt + kp.ecer_seg + kp.ecer_btn), 0)::int AS ecer,
			       COALESCE(SUM(kp.koli_hv_jkt + kp.koli_hv_seg + kp.koli_hv_btn +
			                    kp.ecer_hv_jkt + kp.ecer_hv_seg + kp.ecer_hv_btn +
			                    kp.awb_hv_jkt + kp.awb_hv_seg + kp.awb_hv_btn), 0)::int AS hv,
			       COALESCE(SUM(kp.koli_jkt), 0)::int AS w_kj,
			       COALESCE(SUM(kp.koli_seg), 0)::int AS w_ks,
			       COALESCE(SUM(kp.koli_btn), 0)::int AS w_kb,
			       COALESCE(SUM(kp.ecer_jkt), 0)::int AS w_ej,
			       COALESCE(SUM(kp.ecer_seg), 0)::int AS w_es,
			       COALESCE(SUM(kp.ecer_btn), 0)::int AS w_eb,
			       COALESCE(SUM(kp.koli_hv_jkt), 0)::int AS w_hkj,
			       COALESCE(SUM(kp.ecer_hv_jkt), 0)::int AS w_hej
			FROM konfirmasi_penjemputan kp
			WHERE kp.id_gudang = $1
			  AND kp.id_input_kapten IS NOT NULL
			  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
			GROUP BY kp.id_input_kapten
		)
		SELECT b.id, b.grup_ke, b.id_ritase,
		       COALESCE(b.jenis_ritase, 'outgoing'), b.ritase_ke,
		       COALESCE(r.kode_ritase, ''), COALESCE(d.nama_driver, 'Driver'),
		       COALESCE(k.plat_nomor, '-'), b.catatan, b.created_at,
		       b.id_stop, b.urutan, b.nama_lokasi, b.nama_sebelum, b.is_start,
		       b.jumlah_awb, b.koli, b.ecer, b.hv,
		       COALESCE(a.awb, 0), COALESCE(a.koli, 0), COALESCE(a.ecer, 0), COALESCE(a.hv, 0),
		       GREATEST(b.jumlah_awb - COALESCE(a.awb, 0), 0),
		       GREATEST(b.koli - COALESCE(a.koli, 0), 0),
		       GREATEST(b.ecer - COALESCE(a.ecer, 0), 0),
		       GREATEST(b.hv - COALESCE(a.hv, 0), 0),
		       GREATEST(b.w_kj - COALESCE(a.w_kj, 0), 0),
		       GREATEST(b.w_ks - COALESCE(a.w_ks, 0), 0),
		       GREATEST(b.w_kb - COALESCE(a.w_kb, 0), 0),
		       GREATEST(b.w_ej - COALESCE(a.w_ej, 0), 0),
		       GREATEST(b.w_es - COALESCE(a.w_es, 0), 0),
		       GREATEST(b.w_eb - COALESCE(a.w_eb, 0), 0),
		       GREATEST(b.w_hkj - COALESCE(a.w_hkj, 0), 0),
		       GREATEST(b.w_hej - COALESCE(a.w_hej, 0), 0)
		FROM base b
		LEFT JOIN amb a ON a.id_input_kapten = b.id
		JOIN ritase r ON r.id_ritase = b.id_ritase
		JOIN driver d ON d.id_driver = r.id_driver
		JOIN kendaraan k ON k.id_kendaraan = r.id_kendaraan
		WHERE LOWER(COALESCE(b.jenis_ritase, '')) = 'outgoing'
		  AND (
		    b.jumlah_awb - COALESCE(a.awb, 0) > 0
		    OR b.koli - COALESCE(a.koli, 0) > 0
		    OR b.ecer - COALESCE(a.ecer, 0) > 0
		    OR b.hv - COALESCE(a.hv, 0) > 0
		  )
		ORDER BY b.ritase_ke ASC, d.nama_driver ASC, b.created_at ASC, b.id ASC
	`, idGudang)
	if err != nil {
		log.Printf("[Gudang] gagal ambil pending: %v", err)
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data pending")
	}
	defer rows.Close()

	list := []map[string]interface{}{}
	for rows.Next() {
		var idGrup, idRitase, idStop int64
		var grupKe, ritKe, urutan int
		var jenis, kode, driver, plat, catatan, namaLokasi, namaSebelum string
		var createdAt time.Time
		var isStart bool
		var inAwb, inKoli, inEcer, inHV int
		var amAwb, amKoli, amEcer, amHV int
		var sAwb, sKoli, sEcer, sHV int
		var sKj, sKs, sKb, sEj, sEs, sEb, sHkj, sHej int
		if err := rows.Scan(&idGrup, &grupKe, &idRitase, &jenis, &ritKe,
			&kode, &driver, &plat, &catatan, &createdAt,
			&idStop, &urutan, &namaLokasi, &namaSebelum, &isStart,
			&inAwb, &inKoli, &inEcer, &inHV,
			&amAwb, &amKoli, &amEcer, &amHV,
			&sAwb, &sKoli, &sEcer, &sHV,
			&sKj, &sKs, &sKb, &sEj, &sEs, &sEb, &sHkj, &sHej); err != nil {
			continue
		}
		list = append(list, map[string]interface{}{
			"id_grup": idGrup, "grup_ke": grupKe,
			"id_ritase": idRitase, "jenis_ritase": jenis, "ritase_ke": ritKe,
			"kode_ritase": kode, "nama_driver": driver, "plat_nomor": plat,
			"catatan": catatan, "created_at": createdAt.Format(time.RFC3339),
			"id_stop": idStop, "urutan": urutan, "nama_lokasi": namaLokasi,
			"nama_sebelum": namaSebelum, "is_start": isStart,
			"input_awb": inAwb, "input_koli": inKoli, "input_ecer": inEcer, "input_hv": inHV,
			"diambil_awb": amAwb, "diambil_koli": amKoli, "diambil_ecer": amEcer, "diambil_hv": amHV,
			"sisa_awb": sAwb, "sisa_koli": sKoli, "sisa_ecer": sEcer, "sisa_hv": sHV,
			"sisa_koli_jkt": sKj, "sisa_koli_seg": sKs, "sisa_koli_btn": sKb,
			"sisa_ecer_jkt": sEj, "sisa_ecer_seg": sEs, "sisa_ecer_btn": sEb,
			"sisa_koli_hv_jkt": sHkj, "sisa_ecer_hv_jkt": sHej,
		})
	}

	return response.OK(c, list)
}

// GetKonfirmasi mengambil riwayat serah terima hari ini (WIB).
// GET /api/v1/gudang-muatan/konfirmasi
func (h *Handler) GetKonfirmasi(c echo.Context) error {
	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, _, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	rows, err := h.DB.Query(ctx, `
		WITH base AS (
			SELECT ik.id,
			       ROW_NUMBER() OVER (
			         PARTITION BY ik.id_ritase
			         ORDER BY ik.created_at ASC, ik.id ASC
			       ) AS grup_ke
			FROM input_kapten ik
			WHERE ik.id_gudang = $1
			  AND ik.id_ritase IS NOT NULL
			  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		)
		SELECT kp.id, kp.id_ritase, COALESCE(kp.id_input_kapten, 0),
		       COALESCE(b.grup_ke, 0), kp.jenis_ritase, kp.ritase_ke,
		       COALESCE(kp.jumlah_awb, 0),
		       COALESCE(kp.koli_jkt, 0), COALESCE(kp.koli_seg, 0), COALESCE(kp.koli_btn, 0),
		       COALESCE(kp.ecer_jkt, 0), COALESCE(kp.ecer_seg, 0), COALESCE(kp.ecer_btn, 0),
		       COALESCE(kp.foto_penjemputan_url, ''),
		       COALESCE(kp.catatan, ''),
		       kp.created_at,
		       COALESCE(r.kode_ritase, ''),
		       COALESCE(d.nama_driver, '')
		FROM konfirmasi_penjemputan kp
		LEFT JOIN base b ON b.id = kp.id_input_kapten
		LEFT JOIN ritase r ON r.id_ritase = kp.id_ritase
		LEFT JOIN driver d ON d.id_driver = r.id_driver
		WHERE kp.id_gudang = $1
		  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		ORDER BY kp.created_at DESC
	`, idGudang)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat")
	}
	defer rows.Close()

	list := []map[string]interface{}{}
	for rows.Next() {
		var id, idRitase, idGrup int64
		var grupKe int
		var jenis string
		var ritKe, awb, kj, ks, kb, ej, es, eb int
		var foto, catatan, kode, driver string
		var createdAt time.Time
		if err := rows.Scan(&id, &idRitase, &idGrup, &grupKe, &jenis, &ritKe,
			&awb, &kj, &ks, &kb, &ej, &es, &eb,
			&foto, &catatan, &createdAt, &kode, &driver); err != nil {
			continue
		}
		tKoli := kj + ks + kb
		tEcer := ej + es + eb
		list = append(list, map[string]interface{}{
			"id": id, "id_ritase": idRitase, "id_grup": idGrup, "grup_ke": grupKe,
			"jenis_ritase": jenis, "ritase_ke": ritKe,
			"jumlah_awb": awb,
			"koli_jkt":   kj, "koli_seg": ks, "koli_btn": kb,
			"ecer_jkt": ej, "ecer_seg": es, "ecer_btn": eb,
			"total_koli": tKoli, "total_ecer": tEcer,
			"foto_penjemputan_url": foto, "catatan": catatan,
			"created_at":  createdAt.Format(time.RFC3339),
			"kode_ritase": kode, "nama_driver": driver,
		})
	}

	return response.OK(c, map[string]interface{}{
		"riwayat": list,
	})
}

// GetRitase mengambil ritase hari ini (WIB) yang punya titik muat di gudang
// outgoing dan sudah ada driver + kendaraan — kandidat pemilih driver saat input.
// Semua stop Gudang Outgoing valid, termasuk titik awal (urutan 1).
// GET /api/v1/gudang-muatan/ritase
func (h *Handler) GetRitase(c echo.Context) error {
	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, _, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	wib, _ := time.LoadLocation("Asia/Jakarta")
	if wib == nil {
		wib = time.FixedZone("WIB", 7*60*60)
	}
	hariIni := time.Now().In(wib).Format("2006-01-02")

	rows, err := h.DB.Query(ctx, `
		WITH ritase_hari AS (
			SELECT r.id_ritase, r.kode_ritase, r.ritase_ke, r.status,
			       r.jam_mulai, r.jam_selesai, r.jenis_ritase,
			       r.id_driver, r.id_kendaraan
			FROM ritase r
			WHERE r.tanggal = $2
			  AND LOWER(COALESCE(r.jenis_ritase, '')) = 'outgoing'
			  AND LOWER(COALESCE(r.status, '')) NOT IN ('selesai', 'batal', 'cancelled', 'dibatalkan')
			  AND `+jktGatewayExistsSQL+`
		),
		stop_ctx AS (
			SELECT rs.id_stop, rs.id_ritase, rs.id_gudang, rs.urutan,
			       COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point,
			                NULLIF(rs.keterangan, ''), '') AS nama_lokasi,
			       LAG(COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point,
			                    NULLIF(rs.keterangan, ''), ''))
			         OVER (PARTITION BY rs.id_ritase ORDER BY rs.urutan ASC, rs.id_stop ASC) AS nama_sebelum
			FROM ritase_stop rs
			JOIN ritase_hari rh ON rh.id_ritase = rs.id_ritase
			LEFT JOIN implant i ON i.id_implant = rs.id_implant
			LEFT JOIN seller s ON s.id_seller = rs.id_seller
			LEFT JOIN gudang g ON g.id_gudang = rs.id_gudang
			LEFT JOIN drop_point dp ON dp.id_drop_point = rs.id_drop_point
		)
		SELECT rh.id_ritase, rh.kode_ritase, rh.ritase_ke, rh.status,
		       rh.jam_mulai, rh.jam_selesai, rh.jenis_ritase,
		       COALESCE(d.nama_driver, 'Driver'), COALESCE(k.plat_nomor, '-'),
		       sc.id_stop, sc.urutan, (sc.urutan = 1) AS is_start,
		       sc.nama_lokasi, COALESCE(sc.nama_sebelum, '')
		FROM ritase_hari rh
		JOIN stop_ctx sc ON sc.id_ritase = rh.id_ritase AND sc.id_gudang = $1
		JOIN driver d ON d.id_driver = rh.id_driver
		JOIN kendaraan k ON k.id_kendaraan = rh.id_kendaraan
		ORDER BY rh.ritase_ke ASC, rh.id_ritase ASC, sc.urutan ASC, sc.id_stop ASC
	`, idGudang, hariIni)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data ritase")
	}
	defer rows.Close()

	list := []map[string]interface{}{}
	for rows.Next() {
		var idRitase, idStop int64
		var kode, status, namaDriver, plat, namaLokasi, namaSebelum string
		var ritKe, urutan int
		var jamMulai, jamSelesai, jenis *string
		var isStart bool
		if err := rows.Scan(&idRitase, &kode, &ritKe, &status,
			&jamMulai, &jamSelesai, &jenis,
			&namaDriver, &plat, &idStop, &urutan, &isStart,
			&namaLokasi, &namaSebelum); err != nil {
			continue
		}
		list = append(list, map[string]interface{}{
			"id_ritase": idRitase, "kode_ritase": kode,
			"ritase_ke": ritKe, "status": status,
			"jam_mulai": jamMulai, "jam_selesai": jamSelesai,
			"jenis_ritase": jenis,
			"nama_driver":  namaDriver, "plat_nomor": plat,
			"id_stop": idStop, "urutan": urutan, "is_start": isStart,
			"nama_lokasi": namaLokasi, "nama_sebelum": namaSebelum,
		})
	}

	return response.OK(c, list)
}

// ConfirmPickupRequest adalah body konfirmasi pengambilan oleh koor gudang.
// Driver/ritase diturunkan dari grup input yang dipilih saat input.
type ConfirmPickupRequest struct {
	IDGrup int64 `json:"id_grup"`

	DiambilAWB       int    `json:"diambil_awb"`
	DiambilKoliJKT   int    `json:"diambil_koli_jkt"`
	DiambilKoliSEG   int    `json:"diambil_koli_seg"`
	DiambilKoliBTN   int    `json:"diambil_koli_btn"`
	DiambilEcerJKT   int    `json:"diambil_ecer_jkt"`
	DiambilEcerSEG   int    `json:"diambil_ecer_seg"`
	DiambilEcerBTN   int    `json:"diambil_ecer_btn"`
	DiambilKoliHVJKT int    `json:"diambil_koli_hv_jkt"`
	DiambilKoliHVSEG int    `json:"diambil_koli_hv_seg"`
	DiambilKoliHVBTN int    `json:"diambil_koli_hv_btn"`
	DiambilEcerHVJKT int    `json:"diambil_ecer_hv_jkt"`
	DiambilEcerHVSEG int    `json:"diambil_ecer_hv_seg"`
	DiambilEcerHVBTN int    `json:"diambil_ecer_hv_btn"`
	DiambilAwbHVJKT  int    `json:"diambil_awb_hv_jkt"`
	DiambilAwbHVSEG  int    `json:"diambil_awb_hv_seg"`
	DiambilAwbHVBTN  int    `json:"diambil_awb_hv_btn"`
	Catatan          string `json:"catatan"`
}

// PostConfirmPickup mencatat realisasi pengambilan untuk satu grup input.
// POST /api/v1/gudang-muatan/confirm-pickup
func (h *Handler) PostConfirmPickup(c echo.Context) error {
	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, _, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	var req ConfirmPickupRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}
	if req.IDGrup <= 0 {
		return response.Error(c, http.StatusBadRequest, "id_grup wajib dipilih")
	}
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		return v
	}
	req.DiambilAWB = clamp(req.DiambilAWB)
	req.DiambilKoliJKT = clamp(req.DiambilKoliJKT)
	req.DiambilKoliSEG = clamp(req.DiambilKoliSEG)
	req.DiambilKoliBTN = clamp(req.DiambilKoliBTN)
	req.DiambilEcerJKT = clamp(req.DiambilEcerJKT)
	req.DiambilEcerSEG = clamp(req.DiambilEcerSEG)
	req.DiambilEcerBTN = clamp(req.DiambilEcerBTN)
	req.DiambilKoliHVJKT = clamp(req.DiambilKoliHVJKT)
	req.DiambilKoliHVSEG = clamp(req.DiambilKoliHVSEG)
	req.DiambilKoliHVBTN = clamp(req.DiambilKoliHVBTN)
	req.DiambilEcerHVJKT = clamp(req.DiambilEcerHVJKT)
	req.DiambilEcerHVSEG = clamp(req.DiambilEcerHVSEG)
	req.DiambilEcerHVBTN = clamp(req.DiambilEcerHVBTN)
	req.DiambilAwbHVJKT = clamp(req.DiambilAwbHVJKT)
	req.DiambilAwbHVSEG = clamp(req.DiambilAwbHVSEG)
	req.DiambilAwbHVBTN = clamp(req.DiambilAwbHVBTN)

	ctx, cancel := context.WithTimeout(c.Request().Context(), 15*time.Second)
	defer cancel()

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal memulai transaksi: "+err.Error())
	}
	defer tx.Rollback(ctx)

	// 1. Lock grup input dan ambil komposisi muatan aslinya.
	var idRitase int64
	var jenis, status string
	var ritKe int
	var inAWB, inKJ, inKS, inKB, inEJ, inES, inEB int
	var inHKJ, inHKS, inHKB, inHEJ, inHES, inHEB, inHAJ, inHAS, inHAB int
	err = tx.QueryRow(ctx, `
		SELECT ik.id_ritase, COALESCE(ik.jenis_ritase, 'outgoing'), ik.ritase_ke,
		       LOWER(COALESCE(r.status, '')),
		       COALESCE(ik.jumlah_awb, 0),
		       COALESCE(ik.koli_jkt, 0), COALESCE(ik.koli_seg, 0), COALESCE(ik.koli_btn, 0),
		       COALESCE(ik.ecer_jkt, 0), COALESCE(ik.ecer_seg, 0), COALESCE(ik.ecer_btn, 0),
		       COALESCE(ik.koli_hv_jkt, 0), COALESCE(ik.koli_hv_seg, 0), COALESCE(ik.koli_hv_btn, 0),
		       COALESCE(ik.ecer_hv_jkt, 0), COALESCE(ik.ecer_hv_seg, 0), COALESCE(ik.ecer_hv_btn, 0),
		       COALESCE(ik.awb_hv_jkt, 0), COALESCE(ik.awb_hv_seg, 0), COALESCE(ik.awb_hv_btn, 0)
		FROM input_kapten ik
		JOIN ritase r ON r.id_ritase = ik.id_ritase
		WHERE ik.id = $1 AND ik.id_gudang = $2
		  AND ik.id_ritase IS NOT NULL
		  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		  AND r.tanggal = (now() AT TIME ZONE 'Asia/Jakarta')::date
		FOR UPDATE OF ik
	`, req.IDGrup, idGudang).Scan(
		&idRitase, &jenis, &ritKe, &status,
		&inAWB, &inKJ, &inKS, &inKB, &inEJ, &inES, &inEB,
		&inHKJ, &inHKS, &inHKB, &inHEJ, &inHES, &inHEB, &inHAJ, &inHAS, &inHAB)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, "grup muatan tidak ditemukan")
	}
	if status == "selesai" || status == "batal" || status == "cancelled" || status == "dibatalkan" {
		return response.Error(c, http.StatusBadRequest, "ritase sudah tidak aktif")
	}

	// 2. Hitung yang sudah pernah diambil untuk grup ini.
	var tAWB, tKJ, tKS, tKB, tEJ, tES, tEB int
	var tHKJ, tHKS, tHKB, tHEJ, tHES, tHEB, tHAJ, tHAS, tHAB int
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(jumlah_awb), 0),
		       COALESCE(SUM(koli_jkt), 0), COALESCE(SUM(koli_seg), 0), COALESCE(SUM(koli_btn), 0),
		       COALESCE(SUM(ecer_jkt), 0), COALESCE(SUM(ecer_seg), 0), COALESCE(SUM(ecer_btn), 0),
		       COALESCE(SUM(koli_hv_jkt), 0), COALESCE(SUM(koli_hv_seg), 0), COALESCE(SUM(koli_hv_btn), 0),
		       COALESCE(SUM(ecer_hv_jkt), 0), COALESCE(SUM(ecer_hv_seg), 0), COALESCE(SUM(ecer_hv_btn), 0),
		       COALESCE(SUM(awb_hv_jkt), 0), COALESCE(SUM(awb_hv_seg), 0), COALESCE(SUM(awb_hv_btn), 0)
		FROM konfirmasi_penjemputan
		WHERE id_gudang = $1 AND id_input_kapten = $2
	`, idGudang, req.IDGrup).Scan(
		&tAWB, &tKJ, &tKS, &tKB, &tEJ, &tES, &tEB,
		&tHKJ, &tHKS, &tHKB, &tHEJ, &tHES, &tHEB, &tHAJ, &tHAS, &tHAB)
	if err != nil {
		log.Printf("[Gudang] gagal hitung realisasi grup %d: %v", req.IDGrup, err)
		return response.Error(c, http.StatusInternalServerError, "gagal menghitung sisa grup")
	}

	sAWB := inAWB - tAWB
	sKJ, sKS, sKB := inKJ-tKJ, inKS-tKS, inKB-tKB
	sEJ, sES, sEB := inEJ-tEJ, inES-tES, inEB-tEB
	sHKJ, sHKS, sHKB := inHKJ-tHKJ, inHKS-tHKS, inHKB-tHKB
	sHEJ, sHES, sHEB := inHEJ-tHEJ, inHES-tHES, inHEB-tHEB
	sHAJ, sHAS, sHAB := inHAJ-tHAJ, inHAS-tHAS, inHAB-tHAB

	if req.DiambilAWB > sAWB ||
		req.DiambilKoliJKT > sKJ || req.DiambilKoliSEG > sKS || req.DiambilKoliBTN > sKB ||
		req.DiambilEcerJKT > sEJ || req.DiambilEcerSEG > sES || req.DiambilEcerBTN > sEB ||
		req.DiambilKoliHVJKT > sHKJ || req.DiambilKoliHVSEG > sHKS || req.DiambilKoliHVBTN > sHKB ||
		req.DiambilEcerHVJKT > sHEJ || req.DiambilEcerHVSEG > sHES || req.DiambilEcerHVBTN > sHEB ||
		req.DiambilAwbHVJKT > sHAJ || req.DiambilAwbHVSEG > sHAS || req.DiambilAwbHVBTN > sHAB {
		return response.Error(c, http.StatusBadRequest, "jumlah diambil melebihi sisa grup")
	}

	totalDiambil := req.DiambilAWB +
		req.DiambilKoliJKT + req.DiambilKoliSEG + req.DiambilKoliBTN +
		req.DiambilEcerJKT + req.DiambilEcerSEG + req.DiambilEcerBTN +
		req.DiambilKoliHVJKT + req.DiambilKoliHVSEG + req.DiambilKoliHVBTN +
		req.DiambilEcerHVJKT + req.DiambilEcerHVSEG + req.DiambilEcerHVBTN +
		req.DiambilAwbHVJKT + req.DiambilAwbHVSEG + req.DiambilAwbHVBTN
	if totalDiambil <= 0 {
		return response.Error(c, http.StatusBadRequest, "jumlah diambil harus lebih dari 0")
	}

	// 3. Catat serah terima dan hubungkan ke grup input.
	var userID interface{}
	if uid, ok := c.Get(appMiddleware.CtxUserID).(int64); ok && uid > 0 {
		userID = uid
	}
	var idKonfirmasi int64
	err = tx.QueryRow(ctx, `
		INSERT INTO konfirmasi_penjemputan (
			id_ritase, id_input_kapten, id_gudang, id_user, jenis_ritase, ritase_ke,
			jumlah_awb,
			koli_jkt, koli_seg, koli_btn,
			ecer_jkt, ecer_seg, ecer_btn,
			koli_hv_jkt, koli_hv_seg, koli_hv_btn,
			ecer_hv_jkt, ecer_hv_seg, ecer_hv_btn,
			awb_hv_jkt, awb_hv_seg, awb_hv_btn,
			catatan
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7,
			$8, $9, $10,
			$11, $12, $13,
			$14, $15, $16,
			$17, $18, $19,
			$20, $21, $22,
			$23
		) RETURNING id
	`, idRitase, req.IDGrup, idGudang, userID, jenis, ritKe,
		req.DiambilAWB,
		req.DiambilKoliJKT, req.DiambilKoliSEG, req.DiambilKoliBTN,
		req.DiambilEcerJKT, req.DiambilEcerSEG, req.DiambilEcerBTN,
		req.DiambilKoliHVJKT, req.DiambilKoliHVSEG, req.DiambilKoliHVBTN,
		req.DiambilEcerHVJKT, req.DiambilEcerHVSEG, req.DiambilEcerHVBTN,
		req.DiambilAwbHVJKT, req.DiambilAwbHVSEG, req.DiambilAwbHVBTN,
		req.Catatan,
	).Scan(&idKonfirmasi)
	if err != nil {
		log.Printf("[Gudang] gagal insert konfirmasi: %v", err)
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan serah terima")
	}

	if _, err := tx.Exec(ctx, `UPDATE input_kapten SET updated_at = NOW() WHERE id = $1`, req.IDGrup); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal memperbarui grup muatan")
	}

	if err := tx.Commit(ctx); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan konfirmasi")
	}

	h.bus.Publish("force_refresh", "gudang_confirm_pickup")

	return response.OK(c, map[string]interface{}{
		"id_grup":       req.IDGrup,
		"id_ritase":     idRitase,
		"id_konfirmasi": idKonfirmasi,
		"sisa": map[string]interface{}{
			"jumlah_awb": sAWB - req.DiambilAWB,
			"sisa_koli":  (sKJ - req.DiambilKoliJKT) + (sKS - req.DiambilKoliSEG) + (sKB - req.DiambilKoliBTN),
			"sisa_ecer":  (sEJ - req.DiambilEcerJKT) + (sES - req.DiambilEcerSEG) + (sEB - req.DiambilEcerBTN),
			"sisa_hv": (sHKJ - req.DiambilKoliHVJKT) + (sHKS - req.DiambilKoliHVSEG) + (sHKB - req.DiambilKoliHVBTN) +
				(sHEJ - req.DiambilEcerHVJKT) + (sHES - req.DiambilEcerHVSEG) + (sHEB - req.DiambilEcerHVBTN) +
				(sHAJ - req.DiambilAwbHVJKT) + (sHAS - req.DiambilAwbHVSEG) + (sHAB - req.DiambilAwbHVBTN),
			"koli_jkt": sKJ - req.DiambilKoliJKT,
			"koli_seg": sKS - req.DiambilKoliSEG,
			"koli_btn": sKB - req.DiambilKoliBTN,
			"ecer_jkt": sEJ - req.DiambilEcerJKT,
			"ecer_seg": sES - req.DiambilEcerSEG,
			"ecer_btn": sEB - req.DiambilEcerBTN,
		},
	})
}

// RegisterRoutes memasang route muatan gudang (butuh JWT + role).
func (h *Handler) RegisterRoutes(g *echo.Group, authMW, roleMW echo.MiddlewareFunc) {
	gm := g.Group("/gudang-muatan", authMW, roleMW)
	gm.POST("/input", h.PostMuatanInput)
	gm.GET("/pending", h.GetPending)
	gm.GET("/konfirmasi", h.GetKonfirmasi)
	gm.GET("/ritase", h.GetRitase)
	gm.POST("/confirm-pickup", h.PostConfirmPickup)
}
