package armada

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	appMiddleware "backend/internal/pkg/middleware"
	"backend/internal/pkg/response"
)

// ManualImplantInputRequest adalah payload input manual muatan implan oleh Tower Control/Admin.
// Jika id_ritase > 0, muatan langsung terhubung ke ritase driver dan masuk ke konfirmasi_penjemputan.
type ManualImplantInputRequest struct {
	IDImplant   int64  `json:"id_implant"`
	IDRitase    int64  `json:"id_ritase"`
	JenisRitase string `json:"jenis_ritase"`
	RitaseKe    int    `json:"ritase_ke"`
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
	AwbHVJKT    int    `json:"awb_hv_jkt"`
	AwbHVSEG    int    `json:"awb_hv_seg"`
	AwbHVBTN    int    `json:"awb_hv_btn"`
	JumlahHV    int    `json:"jumlah_hv"`
	NamaKapten  string `json:"nama_kapten"`
	Tanggal     string `json:"tanggal"`
	JamInput    string `json:"jam_input"`
	Catatan     string `json:"catatan"`
}

// ManualConfirmImplant menangani POST /armada/implant/manual-confirm untuk input muatan implan dari Tower Control.
func (h *Handler) ManualConfirmImplant(c echo.Context) error {
	var req ManualImplantInputRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format data tidak valid")
	}
	if req.IDImplant <= 0 {
		return response.Error(c, http.StatusBadRequest, "id_implant wajib dipilih")
	}
	totalMuatan := req.JumlahAWB + req.KoliJKT + req.KoliSEG + req.KoliBTN + req.EcerJKT + req.EcerSEG + req.EcerBTN + req.JumlahHV
	if totalMuatan <= 0 {
		return response.Error(c, http.StatusBadRequest, "jumlah AWB, koli, ecer, atau HV harus lebih dari 0")
	}

	userID, _ := c.Get(appMiddleware.CtxUserID).(int64)
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "admin"
	}

	res, err := h.svc.repo.SaveManualImplantConfirm(c.Request().Context(), req, userID, username)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, err.Error())
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "implan_barang_update")
	}
	return response.OK(c, res)
}

// SaveManualImplantConfirm menyimpan input_kapten (dan konfirmasi_penjemputan bila id_ritase > 0) dalam 1 transaksi.
func (r *Repository) SaveManualImplantConfirm(ctx context.Context, req ManualImplantInputRequest, userID int64, username string) (map[string]any, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var namaImplant string
	if err := tx.QueryRow(ctx, `SELECT nama_implant FROM implant WHERE id_implant = $1`, req.IDImplant).Scan(&namaImplant); err != nil {
		return nil, fmt.Errorf("implan tidak ditemukan")
	}

	if kaptenName := strings.TrimSpace(req.NamaKapten); kaptenName != "" {
		var kaptenID int64
		if err := tx.QueryRow(ctx, `
			SELECT id_user
			FROM users
			WHERE LOWER(username) LIKE '%' || LOWER($1) || '%'
			ORDER BY (LOWER(COALESCE(role, '')) = 'kapten') DESC, id_user DESC
			LIMIT 1
		`, kaptenName).Scan(&kaptenID); err == nil && kaptenID > 0 {
			userID = kaptenID
		}
	}
	if userID <= 0 {
		_ = tx.QueryRow(ctx, `SELECT id_user FROM users ORDER BY id_user ASC LIMIT 1`).Scan(&userID)
	}

	if req.JumlahHV > 0 && req.AwbHVJKT == 0 && req.AwbHVSEG == 0 && req.AwbHVBTN == 0 &&
		req.KoliHVJKT == 0 && req.KoliHVSEG == 0 && req.KoliHVBTN == 0 &&
		req.EcerHVJKT == 0 && req.EcerHVSEG == 0 && req.EcerHVBTN == 0 {
		req.AwbHVJKT = req.JumlahHV
	}

	jenisRitase := strings.ToLower(strings.TrimSpace(req.JenisRitase))
	if jenisRitase == "" {
		jenisRitase = "outgoing"
	}
	ritaseKe := req.RitaseKe
	if ritaseKe <= 0 {
		ritaseKe = 1
	}

	var idRitasePtr interface{}
	if req.IDRitase > 0 {
		var rJenis string
		var rKe int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(NULLIF(TRIM(jenis_ritase), ''), 'outgoing'), COALESCE(ritase_ke, 1)
			FROM ritase
			WHERE id_ritase = $1
		`, req.IDRitase).Scan(&rJenis, &rKe); err != nil {
			return nil, fmt.Errorf("ritase tidak ditemukan")
		}
		jenisRitase = strings.ToLower(strings.TrimSpace(rJenis))
		ritaseKe = rKe
		idRitasePtr = req.IDRitase
	}

	wib := time.FixedZone("WIB", 7*3600)
	nowWIB := time.Now().In(wib)
	targetWIB := nowWIB
	if tgl := strings.TrimSpace(req.Tanggal); tgl != "" {
		parsedDate, err := time.ParseInLocation("2006-01-02", tgl, wib)
		if err != nil {
			return nil, fmt.Errorf("format tanggal harus YYYY-MM-DD")
		}
		targetWIB = time.Date(parsedDate.Year(), parsedDate.Month(), parsedDate.Day(), nowWIB.Hour(), nowWIB.Minute(), 0, 0, wib)
	}
	if jam := strings.TrimSpace(req.JamInput); jam != "" {
		parsedJam, err := time.Parse("15:04", jam)
		if err != nil {
			return nil, fmt.Errorf("format jam_input harus HH:MM")
		}
		targetWIB = time.Date(targetWIB.Year(), targetWIB.Month(), targetWIB.Day(), parsedJam.Hour(), parsedJam.Minute(), 0, 0, wib)
	}
	targetUTC := targetWIB.UTC()

	catatanInput := strings.TrimSpace(req.Catatan)
	if catatanInput == "" {
		catatanInput = fmt.Sprintf("Input manual (%s)", username)
	}

	var inputID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO input_kapten (
			id_user, id_implant, jenis_ritase, ritase_ke, catatan,
			jumlah_awb, koli_jkt, koli_seg, koli_btn,
			ecer_jkt, ecer_seg, ecer_btn,
			koli_hv_jkt, koli_hv_seg, koli_hv_btn,
			ecer_hv_jkt, ecer_hv_seg, ecer_hv_btn,
			awb_hv_jkt, awb_hv_seg, awb_hv_btn,
			nama_lokasi, id_ritase, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9,
			$10, $11, $12,
			$13, $14, $15,
			$16, $17, $18,
			$19, $20, $21,
			$22, $23, $24, $24
		) RETURNING id
	`, userID, req.IDImplant, jenisRitase, ritaseKe, catatanInput,
		req.JumlahAWB, req.KoliJKT, req.KoliSEG, req.KoliBTN,
		req.EcerJKT, req.EcerSEG, req.EcerBTN,
		req.KoliHVJKT, req.KoliHVSEG, req.KoliHVBTN,
		req.EcerHVJKT, req.EcerHVSEG, req.EcerHVBTN,
		req.AwbHVJKT, req.AwbHVSEG, req.AwbHVBTN,
		namaImplant, idRitasePtr, targetUTC,
	).Scan(&inputID)
	if err != nil {
		return nil, fmt.Errorf("gagal menyimpan input_kapten: %w", err)
	}

	var konfirmasiID int64
	if req.IDRitase > 0 {
		catatanKonf := fmt.Sprintf("Konfirmasi manual (%s - %s)", namaImplant, username)
		if strings.TrimSpace(req.Catatan) != "" {
			catatanKonf = strings.TrimSpace(req.Catatan)
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO konfirmasi_penjemputan (
				id_ritase, id_implant, id_user, jenis_ritase, ritase_ke,
				jumlah_awb,
				koli_jkt, koli_seg, koli_btn,
				ecer_jkt, ecer_seg, ecer_btn,
				koli_hv_jkt, koli_hv_seg, koli_hv_btn,
				ecer_hv_jkt, ecer_hv_seg, ecer_hv_btn,
				awb_hv_jkt, awb_hv_seg, awb_hv_btn,
				catatan, created_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6,
				$7, $8, $9,
				$10, $11, $12,
				$13, $14, $15,
				$16, $17, $18,
				$19, $20, $21,
				$22, $23
			) RETURNING id
		`, req.IDRitase, req.IDImplant, userID, jenisRitase, ritaseKe,
			req.JumlahAWB,
			req.KoliJKT, req.KoliSEG, req.KoliBTN,
			req.EcerJKT, req.EcerSEG, req.EcerBTN,
			req.KoliHVJKT, req.KoliHVSEG, req.KoliHVBTN,
			req.EcerHVJKT, req.EcerHVSEG, req.EcerHVBTN,
			req.AwbHVJKT, req.AwbHVSEG, req.AwbHVBTN,
			catatanKonf, targetUTC,
		).Scan(&konfirmasiID)
		if err != nil {
			return nil, fmt.Errorf("gagal menyimpan konfirmasi_penjemputan: %w", err)
		}

		_, _ = tx.Exec(ctx, `UPDATE ritase SET updated_at = NOW() WHERE id_ritase = $1`, req.IDRitase)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return map[string]any{
		"message":          "muatan implan berhasil disimpan",
		"input_id":         inputID,
		"konfirmasi_id":    konfirmasiID,
		"id_implant":       req.IDImplant,
		"nama_implant":     namaImplant,
		"id_ritase":        req.IDRitase,
		"linked_to_driver": req.IDRitase > 0,
	}, nil
}
