package armada

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	appMiddleware "backend/internal/pkg/middleware"
	"backend/internal/pkg/response"
)

// ExportRowEditRequest adalah payload edit langsung baris di halaman Export Excel.
type ExportRowEditRequest struct {
	SourceType string `json:"source_type"` // "pickup" | "implan" | "gudang" | "dropper"
	RowID      int64  `json:"row_id"`
	Lokasi     string `json:"lokasi"`
	NamaDriver string `json:"nama_driver"`
	JumlahAWB  int    `json:"jumlah_awb"`
	IDRitase   int64  `json:"id_ritase"`
}

// UpdateExportExcelRow menangani PATCH /armada/export-excel/row untuk mengedit
// Toko/Lokasi, Driver/Petugas, dan AWB langsung ke database.
func (h *Handler) UpdateExportExcelRow(c echo.Context) error {
	var req ExportRowEditRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format data tidak valid")
	}
	req.SourceType = strings.ToLower(strings.TrimSpace(req.SourceType))
	req.Lokasi = strings.TrimSpace(req.Lokasi)
	req.NamaDriver = strings.TrimSpace(req.NamaDriver)

	if req.RowID <= 0 {
		return response.Error(c, http.StatusBadRequest, "row_id wajib valid")
	}
	if req.JumlahAWB < 0 {
		return response.Error(c, http.StatusBadRequest, "jumlah_awb tidak boleh negatif")
	}

	if err := h.svc.repo.UpdateExportExcelRow(c.Request().Context(), req); err != nil {
		return response.Error(c, http.StatusBadRequest, err.Error())
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "export_row_updated")
	}
	return response.OK(c, map[string]any{
		"message": "data berhasil diperbarui di database",
		"row_id":  req.RowID,
	})
}

// RequireExportEditRoles membatasi endpoint edit Export Excel untuk tower_control, admin, developer.
func RequireExportEditRoles() echo.MiddlewareFunc {
	return appMiddleware.RequireRoles("tower_control", "admin", "developer")
}

// UpdateExportExcelRow memperbarui data sumber Export Excel (driver_pickup_log / konfirmasi_penjemputan / dropper_input).
func (r *Repository) UpdateExportExcelRow(ctx context.Context, req ExportRowEditRequest) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	switch req.SourceType {
	case "pickup":
		if req.Lokasi == "" {
			return fmt.Errorf("nama toko/seller tidak boleh kosong")
		}
		var newUserID int64
		var newDriverName, newPlat string
		if req.NamaDriver != "" {
			_ = tx.QueryRow(ctx, `
				SELECT u.id_user,
				       COALESCE(NULLIF(TRIM(d.nama_driver), ''), u.username),
				       COALESCE((SELECT dpl.plat_nomor FROM driver_pickup_log dpl WHERE dpl.id_user = u.id_user AND COALESCE(dpl.plat_nomor, '') <> '' ORDER BY dpl.id_log DESC LIMIT 1), '')
				FROM users u
				LEFT JOIN driver d ON d.id_driver = u.id_driver
				WHERE LOWER(TRIM(u.username)) = LOWER(TRIM($1))
				   OR LOWER(TRIM(COALESCE(d.nama_driver, ''))) = LOWER(TRIM($1))
				ORDER BY (LOWER(COALESCE(u.role, '')) = 'driver_pickup') DESC, u.id_user DESC
				LIMIT 1
			`, req.NamaDriver).Scan(&newUserID, &newDriverName, &newPlat)
			if newDriverName == "" {
				newDriverName = req.NamaDriver
			}
		}

		var tagRes int64
		if newUserID > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE driver_pickup_log
				SET asal_seller = $1,
				    jumlah_barang = $2,
				    id_user = $3,
				    nama_driver = $4,
				    plat_nomor = CASE WHEN $5 <> '' THEN $5 ELSE plat_nomor END,
				    updated_at = NOW()
				WHERE id_log = $6
			`, req.Lokasi, req.JumlahAWB, newUserID, newDriverName, newPlat, req.RowID)
			if err != nil {
				return err
			}
			tagRes = tag.RowsAffected()
		} else if req.NamaDriver != "" {
			tag, err := tx.Exec(ctx, `
				UPDATE driver_pickup_log
				SET asal_seller = $1,
				    jumlah_barang = $2,
				    nama_driver = $3,
				    updated_at = NOW()
				WHERE id_log = $4
			`, req.Lokasi, req.JumlahAWB, req.NamaDriver, req.RowID)
			if err != nil {
				return err
			}
			tagRes = tag.RowsAffected()
		} else {
			tag, err := tx.Exec(ctx, `
				UPDATE driver_pickup_log
				SET asal_seller = $1,
				    jumlah_barang = $2,
				    updated_at = NOW()
				WHERE id_log = $3
			`, req.Lokasi, req.JumlahAWB, req.RowID)
			if err != nil {
				return err
			}
			tagRes = tag.RowsAffected()
		}
		if tagRes == 0 {
			return fmt.Errorf("log pickup tidak ditemukan")
		}

	case "implan", "gudang":
		var curRitaseID, curImplantID, curSellerID, curGudangID int64
		var curJenis string
		var curRitKe, curAWB int
		var curDate string
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(id_ritase, 0), COALESCE(id_implant, 0), COALESCE(id_seller, 0), COALESCE(id_gudang, 0),
			       COALESCE(jenis_ritase, 'outgoing'), COALESCE(ritase_ke, 1), COALESCE(jumlah_awb, 0),
			       TO_CHAR((created_at + interval '7 hours')::date, 'YYYY-MM-DD')
			FROM konfirmasi_penjemputan
			WHERE id = $1
		`, req.RowID).Scan(&curRitaseID, &curImplantID, &curSellerID, &curGudangID, &curJenis, &curRitKe, &curAWB, &curDate)
		if err != nil {
			return fmt.Errorf("data konfirmasi tidak ditemukan")
		}

		targetRitaseID := curRitaseID
		targetJenis := curJenis
		targetRitKe := curRitKe
		if req.IDRitase > 0 {
			var rJenis string
			var rKe int
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(NULLIF(TRIM(jenis_ritase), ''), 'outgoing'), COALESCE(ritase_ke, 1)
				FROM ritase WHERE id_ritase = $1
			`, req.IDRitase).Scan(&rJenis, &rKe); err != nil {
				return fmt.Errorf("ritase tujuan tidak ditemukan")
			}
			targetRitaseID = req.IDRitase
			targetJenis = rJenis
			targetRitKe = rKe
		} else if req.NamaDriver != "" {
			var foundRitID int64
			var rJenis string
			var rKe int
			if err := tx.QueryRow(ctx, `
				SELECT r.id_ritase, COALESCE(NULLIF(TRIM(r.jenis_ritase), ''), 'outgoing'), COALESCE(r.ritase_ke, 1)
				FROM ritase r
				JOIN driver d ON d.id_driver = r.id_driver
				WHERE LOWER(TRIM(d.nama_driver)) = LOWER(TRIM($1))
				  AND r.tanggal = $2::date
				ORDER BY r.id_ritase DESC
				LIMIT 1
			`, req.NamaDriver, curDate).Scan(&foundRitID, &rJenis, &rKe); err == nil && foundRitID > 0 {
				targetRitaseID = foundRitID
				targetJenis = rJenis
				targetRitKe = rKe
			}
		}

		newImplantID := curImplantID
		newSellerID := curSellerID
		newGudangID := curGudangID
		if req.Lokasi != "" {
			if req.SourceType == "gudang" {
				var gID int64
				if err := tx.QueryRow(ctx, `SELECT id_gudang FROM gudang WHERE LOWER(TRIM(nama_gudang)) = LOWER(TRIM($1)) LIMIT 1`, req.Lokasi).Scan(&gID); err == nil && gID > 0 {
					newGudangID = gID
				}
			} else {
				var impID int64
				if err := tx.QueryRow(ctx, `SELECT id_implant FROM implant WHERE LOWER(TRIM(nama_implant)) = LOWER(TRIM($1)) LIMIT 1`, req.Lokasi).Scan(&impID); err == nil && impID > 0 {
					newImplantID = impID
					newSellerID = 0
				} else {
					var sID int64
					if err := tx.QueryRow(ctx, `SELECT id_seller FROM seller WHERE LOWER(TRIM(nama_seller)) = LOWER(TRIM($1)) LIMIT 1`, req.Lokasi).Scan(&sID); err == nil && sID > 0 {
						newSellerID = sID
						newImplantID = 0
					}
				}
			}
		}

		var impArg, selArg, gudArg, ritArg interface{}
		if newImplantID > 0 {
			impArg = newImplantID
		}
		if newSellerID > 0 {
			selArg = newSellerID
		}
		if newGudangID > 0 {
			gudArg = newGudangID
		}
		if targetRitaseID > 0 {
			ritArg = targetRitaseID
		}

		if _, err := tx.Exec(ctx, `
			UPDATE konfirmasi_penjemputan
			SET jumlah_awb = $1,
			    id_ritase = $2,
			    jenis_ritase = $3,
			    ritase_ke = $4,
			    id_implant = $5,
			    id_seller = $6,
			    id_gudang = $7
			WHERE id = $8
		`, req.JumlahAWB, ritArg, targetJenis, targetRitKe, impArg, selArg, gudArg, req.RowID); err != nil {
			return err
		}

		// Sinkronkan input_kapten terkait bila cocok tepat pada ritase & lokasi & jumlah sebelumnya
		if curRitaseID > 0 && curImplantID > 0 {
			_, _ = tx.Exec(ctx, `
				UPDATE input_kapten
				SET jumlah_awb = $1,
				    id_ritase = $2,
				    id_implant = $3,
				    nama_lokasi = COALESCE(NULLIF($4, ''), nama_lokasi),
				    updated_at = NOW()
				WHERE id_ritase = $5
				  AND id_implant = $6
				  AND jumlah_awb = $7
			`, req.JumlahAWB, ritArg, impArg, req.Lokasi, curRitaseID, curImplantID, curAWB)
		}

	case "dropper":
		if req.Lokasi == "" {
			return fmt.Errorf("nama seller dropper tidak boleh kosong")
		}
		var newSellerID int64
		_ = tx.QueryRow(ctx, `SELECT id_seller FROM seller WHERE LOWER(TRIM(nama_seller)) = LOWER(TRIM($1)) LIMIT 1`, req.Lokasi).Scan(&newSellerID)

		var tagRes int64
		if newSellerID > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE dropper_input
				SET id_seller = $1,
				    nama_seller = $2,
				    jumlah_awb = $3,
				    updated_at = NOW()
				WHERE id = $4
			`, newSellerID, req.Lokasi, req.JumlahAWB, req.RowID)
			if err != nil {
				return err
			}
			tagRes = tag.RowsAffected()
		} else {
			tag, err := tx.Exec(ctx, `
				UPDATE dropper_input
				SET nama_seller = $1,
				    jumlah_awb = $2,
				    updated_at = NOW()
				WHERE id = $3
			`, req.Lokasi, req.JumlahAWB, req.RowID)
			if err != nil {
				return err
			}
			tagRes = tag.RowsAffected()
		}
		if tagRes == 0 {
			return fmt.Errorf("entri dropper tidak ditemukan")
		}

	default:
		return fmt.Errorf("source_type tidak didukung")
	}

	return tx.Commit(ctx)
}
