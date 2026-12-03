package armada

import (
	"context"
	"fmt"
	"strings"
)

// ForceFinishDriverPickup menyelesaikan sesi aktif driver pickup oleh developer (ketika driver lupa klik sampai gudang / HP mati).
func (r *Repository) ForceFinishDriverPickup(ctx context.Context, idUser int64, namaDriver, platNomor, catatan, byUsername string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var resolvedNama string
	var resolvedIDDriver int64
	if idUser > 0 {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(d.nama_driver, u.username), COALESCE(u.id_driver, 0)
			FROM users u
			LEFT JOIN driver d ON d.id_driver = u.id_driver
			WHERE u.id_user = $1
		`, idUser).Scan(&resolvedNama, &resolvedIDDriver)
	}
	if strings.TrimSpace(namaDriver) != "" {
		resolvedNama = strings.TrimSpace(namaDriver)
	}
	if resolvedNama == "" {
		return fmt.Errorf("driver pickup tidak ditemukan")
	}
	if resolvedIDDriver <= 0 {
		_ = tx.QueryRow(ctx, `
			SELECT id_driver FROM driver
			WHERE LOWER(TRIM(nama_driver)) = LOWER(TRIM($1))
			ORDER BY id_driver DESC LIMIT 1
		`, resolvedNama).Scan(&resolvedIDDriver)
	}

	resolvedPlat := strings.TrimSpace(platNomor)
	if resolvedPlat == "" && idUser > 0 {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(plat_nomor, '')
			FROM driver_pickup_log
			WHERE id_user = $1 AND plat_nomor IS NOT NULL AND plat_nomor <> ''
			ORDER BY id_log DESC LIMIT 1
		`, idUser).Scan(&resolvedPlat)
	}

	note := strings.TrimSpace(catatan)
	if note == "" {
		note = "Diselesaikan paksa oleh developer"
	}

	var idUserVal interface{} = idUser
	if idUser <= 0 {
		idUserVal = nil
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO driver_pickup_log (
			id_user, nama_driver, plat_nomor, tanggal,
			jumlah_barang, koli, ecer, high_value,
			status, catatan, asal_seller, foto_url, created_by, updated_at
		) VALUES (
			$1, $2, $3, (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE,
			0, 0, 0, 0,
			'selesai', $4, 'Gudang', '', $5, CURRENT_TIMESTAMP
		)
	`, idUserVal, resolvedNama, resolvedPlat, note, byUsername)
	if err != nil {
		return err
	}

	if resolvedIDDriver > 0 {
		_, _ = tx.Exec(ctx, `
			UPDATE armada_tracking
			SET status = 'Selesai',
			    id_ritase = NULL,
			    nama_lokasi = 'Gudang',
			    jumlah_koli = 0,
			    jumlah_ecer = 0,
			    jumlah_high_value = 0,
			    last_update = NOW()
			WHERE id_driver = $1
		`, resolvedIDDriver)
	}

	return tx.Commit(ctx)
}

// ForceFinishRitase menyelesaikan ritase reguler/gateway secara paksa oleh developer.
func (r *Repository) ForceFinishRitase(ctx context.Context, idRitase int64, catatan, byUsername string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var currentStatus, gatewayName string
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(r.status, ''), COALESCE(dp.nama_drop_point, 'Gateway')
		FROM ritase r
		LEFT JOIN drop_point dp ON dp.id_drop_point = r.id_drop_point
		WHERE r.id_ritase = $1
	`, idRitase).Scan(&currentStatus, &gatewayName)
	if err != nil {
		return fmt.Errorf("ritase tidak ditemukan")
	}
	if strings.EqualFold(currentStatus, "selesai") {
		return fmt.Errorf("ritase sudah berstatus selesai")
	}

	_, err = tx.Exec(ctx, `
		UPDATE ritase
		SET status = 'selesai',
		    jam_berangkat = COALESCE(jam_berangkat, (NOW() AT TIME ZONE 'Asia/Jakarta')::time),
		    jam_tiba = COALESCE(jam_tiba, (NOW() AT TIME ZONE 'Asia/Jakarta')::time),
		    updated_at = NOW()
		WHERE id_ritase = $1
	`, idRitase)
	if err != nil {
		return err
	}

	_, _ = tx.Exec(ctx, `
		UPDATE armada_tracking
		SET status = 'Selesai',
		    nama_lokasi = $2,
		    last_update = NOW()
		WHERE id_ritase = $1
	`, idRitase, gatewayName)

	_, err = tx.Exec(ctx, `
		INSERT INTO ritase_event (
			id_ritase, status, latitude, longitude, nama_lokasi, durasi_detik,
			koli_jkt, koli_seg, koli_btn, ecer_jkt, ecer_seg, ecer_btn,
			koli_hv_jkt, koli_hv_seg, koli_hv_btn, ecer_hv_jkt, ecer_hv_seg, ecer_hv_btn,
			jumlah_koli, jumlah_ecer, jumlah_high_value,
			foto_manifest_url, input_by, input_by_id
		)
		SELECT
			$1, 'Selesai', 0, 0, $2, 0,
			0, 0, 0, 0, 0, 0,
			0, 0, 0, 0, 0, 0,
			0, 0, 0,
			'', 'developer', 0
		WHERE NOT EXISTS (
			SELECT 1 FROM ritase_event WHERE id_ritase = $1 AND status = 'Selesai'
		)
	`, idRitase, gatewayName)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}
