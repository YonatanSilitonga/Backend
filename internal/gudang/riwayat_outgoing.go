package gudang

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"backend/internal/pkg/response"
	"backend/internal/pkg/timeutil"
)

type outgoingMuatan struct {
	AWB  int `json:"awb"`
	Koli int `json:"koli"`
	Ecer int `json:"ecer"`
	HV   int `json:"hv"`
}

type outgoingKonfirmasi struct {
	ID        int64  `json:"id"`
	Waktu     string `json:"waktu"`
	JumlahAWB int    `json:"jumlah_awb"`
	Koli      int    `json:"koli"`
	Ecer      int    `json:"ecer"`
	HV        int    `json:"hv"`
	Catatan   string `json:"catatan"`
	Foto      string `json:"foto_penjemputan_url"`
}

type outgoingGrup struct {
	IDInput    int64                `json:"id_input"`
	GrupKe     int                  `json:"grup_ke"`
	NamaKoor   string               `json:"nama_koor"`
	NamaLokasi string               `json:"nama_lokasi"`
	WaktuInput string               `json:"waktu_input"`
	Input      outgoingMuatan       `json:"input"`
	Diambil    outgoingMuatan       `json:"diambil"`
	Sisa       outgoingMuatan       `json:"sisa"`
	Status     string               `json:"status"`
	Konfirmasi []outgoingKonfirmasi `json:"konfirmasi"`
}

type outgoingRit struct {
	IDRitase         int64           `json:"id_ritase"`
	KodeRitase       string          `json:"kode_ritase"`
	RitaseKe         int             `json:"ritase_ke"`
	JenisRitase      string          `json:"jenis_ritase"`
	StatusRitase     string          `json:"status_ritase"`
	Tanggal          string          `json:"tanggal"`
	NamaDriver       string          `json:"nama_driver"`
	PlatNomor        string          `json:"plat_nomor"`
	KoorNames        []string        `json:"koor_names"`
	JumlahGrup       int             `json:"jumlah_grup"`
	JumlahKonfirmasi int             `json:"jumlah_konfirmasi"`
	Input            outgoingMuatan  `json:"input"`
	Diambil          outgoingMuatan  `json:"diambil"`
	Sisa             outgoingMuatan  `json:"sisa"`
	Status           string          `json:"status"`
	WaktuTerakhir    string          `json:"waktu_terakhir"`
	Grup             []*outgoingGrup `json:"grup"`
	koorSet          map[string]struct{}
	lastActivity     time.Time
}

type outgoingRingkasan struct {
	TotalRit         int `json:"total_rit"`
	Belum            int `json:"belum"`
	Sebagian         int `json:"sebagian"`
	Lengkap          int `json:"lengkap"`
	TotalInputKoli   int `json:"total_input_koli"`
	TotalDiambilKoli int `json:"total_diambil_koli"`
	TotalSisaKoli    int `json:"total_sisa_koli"`
}

func totalMuatan(m outgoingMuatan) int {
	return m.AWB + m.Koli + m.Ecer + m.HV
}

func sisaMuatan(input, diambil outgoingMuatan) outgoingMuatan {
	max0 := func(v int) int {
		if v < 0 {
			return 0
		}
		return v
	}
	return outgoingMuatan{
		AWB:  max0(input.AWB - diambil.AWB),
		Koli: max0(input.Koli - diambil.Koli),
		Ecer: max0(input.Ecer - diambil.Ecer),
		HV:   max0(input.HV - diambil.HV),
	}
}

func statusMuatan(input, diambil outgoingMuatan) string {
	if totalMuatan(diambil) == 0 {
		return "belum"
	}
	if totalMuatan(sisaMuatan(input, diambil)) > 0 {
		return "sebagian"
	}
	return "lengkap"
}

func tambahMuatan(target *outgoingMuatan, source outgoingMuatan) {
	target.AWB += source.AWB
	target.Koli += source.Koli
	target.Ecer += source.Ecer
	target.HV += source.HV
}

func (h *Handler) GetRiwayatOutgoing(c echo.Context) error {
	tanggal := strings.TrimSpace(c.QueryParam("tanggal"))
	if tanggal == "" {
		tanggal = timeutil.NowWIB().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", tanggal); err != nil {
		return response.Error(c, http.StatusBadRequest, "tanggal tidak valid")
	}

	ctx0, cancel0 := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel0()
	idGudang, _, err := h.resolveOutgoingGudang(ctx0)
	if err != nil || idGudang == 0 {
		return response.Error(c, http.StatusBadRequest, "gudang outgoing tidak ditemukan")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	rows, err := h.DB.Query(ctx, `
		SELECT ik.id, ik.id_ritase,
		       COALESCE(r.kode_ritase, ''),
		       COALESCE(r.ritase_ke, ik.ritase_ke, 0),
		       COALESCE(ik.jenis_ritase, r.jenis_ritase, 'outgoing'),
		       COALESCE(r.status, ''),
		       COALESCE(r.tanggal, (ik.created_at + interval '7 hours')::date)::text,
		       COALESCE(d.nama_driver, ''),
		       COALESCE(k.plat_nomor, ''),
		       COALESCE(ik.nama_lokasi, ''),
		       COALESCE(NULLIF(kg.nama, ''), NULLIF(u.username, ''), 'Koor Gudang'),
		       COALESCE(ik.jumlah_awb, 0),
		       COALESCE(ik.koli_jkt, 0) + COALESCE(ik.koli_seg, 0) + COALESCE(ik.koli_btn, 0),
		       COALESCE(ik.ecer_jkt, 0) + COALESCE(ik.ecer_seg, 0) + COALESCE(ik.ecer_btn, 0),
		       COALESCE(ik.koli_hv_jkt, 0) + COALESCE(ik.koli_hv_seg, 0) + COALESCE(ik.koli_hv_btn, 0) +
		       COALESCE(ik.ecer_hv_jkt, 0) + COALESCE(ik.ecer_hv_seg, 0) + COALESCE(ik.ecer_hv_btn, 0) +
		       COALESCE(ik.awb_hv_jkt, 0) + COALESCE(ik.awb_hv_seg, 0) + COALESCE(ik.awb_hv_btn, 0),
		       ik.created_at,
		       COALESCE(kp.id, 0),
		       COALESCE(kp.jumlah_awb, 0),
		       COALESCE(kp.koli_jkt, 0) + COALESCE(kp.koli_seg, 0) + COALESCE(kp.koli_btn, 0),
		       COALESCE(kp.ecer_jkt, 0) + COALESCE(kp.ecer_seg, 0) + COALESCE(kp.ecer_btn, 0),
		       COALESCE(kp.koli_hv_jkt, 0) + COALESCE(kp.koli_hv_seg, 0) + COALESCE(kp.koli_hv_btn, 0) +
		       COALESCE(kp.ecer_hv_jkt, 0) + COALESCE(kp.ecer_hv_seg, 0) + COALESCE(kp.ecer_hv_btn, 0) +
		       COALESCE(kp.awb_hv_jkt, 0) + COALESCE(kp.awb_hv_seg, 0) + COALESCE(kp.awb_hv_btn, 0),
		       COALESCE(kp.foto_penjemputan_url, ''),
		       COALESCE(kp.catatan, ''),
		       kp.created_at
		FROM input_kapten ik
		JOIN ritase r ON r.id_ritase = ik.id_ritase
		LEFT JOIN driver d ON d.id_driver = r.id_driver
		LEFT JOIN kendaraan k ON k.id_kendaraan = r.id_kendaraan
		LEFT JOIN users u ON u.id_user = ik.id_user
		LEFT JOIN koordinator_gudang kg ON kg.id_koor_gudang = u.id_koor_gudang
		LEFT JOIN konfirmasi_penjemputan kp
		       ON kp.id_input_kapten = ik.id
		      AND kp.id_gudang = ik.id_gudang
		WHERE ik.id_gudang = $1
		  AND ik.id_ritase IS NOT NULL
		  AND COALESCE(r.tanggal, (ik.created_at + interval '7 hours')::date) = $2::date
		ORDER BY r.ritase_ke ASC, r.kode_ritase ASC, ik.created_at ASC, ik.id ASC,
		         kp.created_at ASC, kp.id ASC
	`, idGudang, tanggal)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat outgoing")
	}
	defer rows.Close()

	ritMap := map[int64]*outgoingRit{}
	groupMap := map[int64]*outgoingGrup{}
	list := []*outgoingRit{}

	for rows.Next() {
		var idInput, idRitase, idKonfirmasi int64
		var kode, jenis, statusRit, tanggalRit, driver, plat, lokasi, koor string
		var ritaseKe int
		var inAWB, inKoli, inEcer, inHV int
		var createdAt time.Time
		var kpAWB, kpKoli, kpEcer, kpHV int
		var foto, catatan string
		var kpCreatedAt *time.Time

		if err := rows.Scan(
			&idInput, &idRitase, &kode, &ritaseKe, &jenis, &statusRit, &tanggalRit,
			&driver, &plat, &lokasi, &koor,
			&inAWB, &inKoli, &inEcer, &inHV, &createdAt,
			&idKonfirmasi, &kpAWB, &kpKoli, &kpEcer, &kpHV,
			&foto, &catatan, &kpCreatedAt,
		); err != nil {
			continue
		}

		rit, ok := ritMap[idRitase]
		if !ok {
			rit = &outgoingRit{
				IDRitase:     idRitase,
				KodeRitase:   kode,
				RitaseKe:     ritaseKe,
				JenisRitase:  jenis,
				StatusRitase: statusRit,
				Tanggal:      tanggalRit,
				NamaDriver:   driver,
				PlatNomor:    plat,
				KoorNames:    []string{},
				Grup:         []*outgoingGrup{},
				koorSet:      map[string]struct{}{},
			}
			ritMap[idRitase] = rit
			list = append(list, rit)
		}
		if koor != "" {
			if _, exists := rit.koorSet[koor]; !exists {
				rit.koorSet[koor] = struct{}{}
				rit.KoorNames = append(rit.KoorNames, koor)
			}
		}
		if createdAt.After(rit.lastActivity) {
			rit.lastActivity = createdAt
		}

		grup, ok := groupMap[idInput]
		if !ok {
			grup = &outgoingGrup{
				IDInput:    idInput,
				GrupKe:     len(rit.Grup) + 1,
				NamaKoor:   koor,
				NamaLokasi: lokasi,
				WaktuInput: createdAt.Format(time.RFC3339),
				Input: outgoingMuatan{
					AWB:  inAWB,
					Koli: inKoli,
					Ecer: inEcer,
					HV:   inHV,
				},
				Konfirmasi: []outgoingKonfirmasi{},
			}
			groupMap[idInput] = grup
			rit.Grup = append(rit.Grup, grup)
			tambahMuatan(&rit.Input, grup.Input)
		}

		if idKonfirmasi > 0 {
			waktu := ""
			if kpCreatedAt != nil {
				waktu = kpCreatedAt.Format(time.RFC3339)
				if kpCreatedAt.After(rit.lastActivity) {
					rit.lastActivity = *kpCreatedAt
				}
			}
			konfirmasi := outgoingKonfirmasi{
				ID:        idKonfirmasi,
				Waktu:     waktu,
				JumlahAWB: kpAWB,
				Koli:      kpKoli,
				Ecer:      kpEcer,
				HV:        kpHV,
				Catatan:   catatan,
				Foto:      foto,
			}
			grup.Konfirmasi = append(grup.Konfirmasi, konfirmasi)
			tambahMuatan(&grup.Diambil, outgoingMuatan{
				AWB:  kpAWB,
				Koli: kpKoli,
				Ecer: kpEcer,
				HV:   kpHV,
			})
			tambahMuatan(&rit.Diambil, outgoingMuatan{
				AWB:  kpAWB,
				Koli: kpKoli,
				Ecer: kpEcer,
				HV:   kpHV,
			})
			rit.JumlahKonfirmasi++
		}
	}
	if err := rows.Err(); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal membaca riwayat outgoing")
	}

	ringkasan := outgoingRingkasan{}
	output := make([]*outgoingRit, 0, len(list))
	for _, rit := range list {
		rit.JumlahGrup = len(rit.Grup)
		sort.Strings(rit.KoorNames)
		for _, grup := range rit.Grup {
			grup.Sisa = sisaMuatan(grup.Input, grup.Diambil)
			grup.Status = statusMuatan(grup.Input, grup.Diambil)
		}
		rit.Sisa = sisaMuatan(rit.Input, rit.Diambil)
		rit.Status = statusMuatan(rit.Input, rit.Diambil)
		if !rit.lastActivity.IsZero() {
			rit.WaktuTerakhir = rit.lastActivity.Format(time.RFC3339)
		}

		ringkasan.TotalRit++
		ringkasan.TotalInputKoli += rit.Input.Koli
		ringkasan.TotalDiambilKoli += rit.Diambil.Koli
		ringkasan.TotalSisaKoli += rit.Sisa.Koli
		switch rit.Status {
		case "belum":
			ringkasan.Belum++
		case "sebagian":
			ringkasan.Sebagian++
		case "lengkap":
			ringkasan.Lengkap++
		}
		output = append(output, rit)
	}

	return response.OK(c, map[string]interface{}{
		"tanggal":   tanggal,
		"ringkasan": ringkasan,
		"riwayat":   output,
	})
}

func (h *Handler) RegisterReadRoutes(g *echo.Group, authMW, roleMW echo.MiddlewareFunc) {
	gm := g.Group("/gudang-muatan", authMW, roleMW)
	gm.GET("/riwayat-outgoing", h.GetRiwayatOutgoing)
}
