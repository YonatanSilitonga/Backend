package armada

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound = errors.New("data tidak ditemukan")
)

// Repository mengakses tabel-tabel armada.
type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

/* ---------- Kendaraan ---------- */

func (r *Repository) ListKendaraan(ctx context.Context) ([]Kendaraan, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id_kendaraan, plat_nomor, jenis_kendaraan,
		       kapasitas_kg, status_kendaraan
		FROM kendaraan
		ORDER BY id_kendaraan
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Kendaraan
	for rows.Next() {
		var k Kendaraan
		if err := rows.Scan(&k.ID, &k.PlatNomor, &k.JenisKendaraan,
			&k.KapasitasKg, &k.StatusKendaraan); err != nil {
			return nil, err
		}
		items = append(items, k)
	}
	return items, rows.Err()
}

/* ---------- Driver ---------- */

func (r *Repository) ListDriver(ctx context.Context) ([]Driver, error) {
	rows, err := r.db.Query(ctx, `
		SELECT d.id_driver, d.nama_driver, d.no_hp, d.no_sim, d.jenis_sim, d.status_driver,
		       k.plat_nomor, t.id_kendaraan,
		       CASE WHEN t.last_update IS NOT NULL AND t.last_update > now() - interval '5 minutes' THEN true ELSE false END AS tracking_fresh
		FROM driver d
		LEFT JOIN LATERAL (
			SELECT id_kendaraan, last_update
			FROM armada_tracking
			WHERE id_driver = d.id_driver
			ORDER BY last_update DESC
			LIMIT 1
		) t ON true
		LEFT JOIN kendaraan k ON k.id_kendaraan = t.id_kendaraan
		ORDER BY d.id_driver
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Driver
	for rows.Next() {
		var d Driver
		if err := rows.Scan(&d.ID, &d.NamaDriver, &d.NoHP, &d.NoSIM, &d.JenisSIM, &d.StatusDriver,
			&d.PlatNomor, &d.IDKendaraan, &d.TrackingFresh); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}

/* ---------- Ritase ---------- */

const ritaseSelect = `
	WITH muatan AS (
		SELECT id_ritase,
		       sum(jumlah_koli) AS koli,
		       sum(jumlah_high_value) AS hv,
		       sum(jumlah_ecer) AS ecer
		FROM ritase_event
		WHERE status IN ('Bongkar Muat Barang', 'Muat Barang')
		GROUP BY id_ritase
	)
	SELECT r.id_ritase, r.kode_ritase, COALESCE(r.tanggal::text, ''),
	       r.id_driver, COALESCE(d.nama_driver,''),
	       r.id_kendaraan, COALESCE(k.plat_nomor,''),
	       0 AS id_seller, '' AS nama_seller,
	       COALESCE(r.id_drop_point, 0), COALESCE(dp.nama_drop_point,''),
	       COALESCE(r.ritase_ke, 1), COALESCE(r.jenis_ritase, 'outgoing'),
	       COALESCE(r.total_awb, 0), COALESCE(m.koli, 0),
	       COALESCE(m.hv, 0), COALESCE(m.ecer, 0),
	       COALESCE(r.paket_tertinggal, 0), COALESCE(r.alasan_tertinggal, ''),
	       COALESCE(TO_CHAR((SELECT MIN(e.created_at) + interval '7 hours' FROM ritase_event e WHERE e.id_ritase = r.id_ritase), 'HH24:MI'), ''),
	       COALESCE(TO_CHAR((SELECT MAX(e.created_at) + interval '7 hours' FROM ritase_event e WHERE e.id_ritase = r.id_ritase AND e.status = 'Selesai'), 'HH24:MI'), ''),
	       TO_CHAR(r.jam_mulai, 'HH24:MI'), TO_CHAR(r.jam_selesai, 'HH24:MI'),
		COALESCE(r.status, 'direncanakan'),
		COALESCE(r.created_at::text, ''),
		COALESCE(r.updated_at::text, ''),
		COALESCE(u1.username, '') AS created_by_name,
		COALESCE(u2.username, '') AS updated_by_name
	FROM ritase r
	LEFT JOIN driver d ON d.id_driver = r.id_driver
	LEFT JOIN kendaraan k ON k.id_kendaraan = r.id_kendaraan
	LEFT JOIN drop_point dp ON dp.id_drop_point = r.id_drop_point
	LEFT JOIN muatan m ON m.id_ritase = r.id_ritase
	LEFT JOIN users u1 ON u1.id_user = r.created_by
	LEFT JOIN users u2 ON u2.id_user = r.updated_by
`

func scanRitase(row pgx.Row) (*Ritase, error) {
	var r Ritase
	err := row.Scan(&r.ID, &r.KodeRitase, &r.Tanggal,
		&r.IDDriver, &r.NamaDriver,
		&r.IDKendaraan, &r.PlatNomor,
		&r.IDSeller, &r.NamaSeller,
		&r.IDDropPoint, &r.NamaDropPoint,
		&r.RitaseKe, &r.JenisRitase, &r.TotalAWB, &r.TotalKoli,
		&r.TotalHighValue, &r.TotalEceran,
		&r.PaketTertinggal, &r.AlasanTertinggal,
		&r.JamBerangkat, &r.JamTiba,
		&r.JamMulai, &r.JamSelesai,
		&r.Status, &r.CreatedAt, &r.UpdatedAt, &r.CreatedByName, &r.UpdatedByName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListRitase mengambil semua penugasan, opsional filter driver/tanggal.
func (r *Repository) ListRitase(ctx context.Context, idDriver int64, startDate, endDate string) ([]Ritase, error) {
	query := ritaseSelect + `
		WHERE 1=1
	`
	var args []interface{}
	if idDriver > 0 {
		args = append(args, idDriver)
		query += " AND r.id_driver = $" + fmt.Sprint(len(args))
	}
	if startDate != "" && endDate != "" {
		args = append(args, startDate)
		query += " AND r.tanggal >= $" + fmt.Sprint(len(args))
		args = append(args, endDate)
		query += " AND r.tanggal <= $" + fmt.Sprint(len(args))
	} else if startDate != "" {
		args = append(args, startDate)
		query += " AND r.tanggal = $" + fmt.Sprint(len(args))
	} else {
		query += " AND r.tanggal >= current_date - interval '30 days'"
	}
	query += " ORDER BY r.tanggal DESC, r.ritase_ke, r.id_ritase DESC"

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Ritase
	for rows.Next() {
		rit, err := scanRitase(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *rit)
	}
	return items, rows.Err()
}

// ListStops mengambil daftar titik perhentian (stops) rute penugasan ritase.
func (r *Repository) ListStops(ctx context.Context, idRitase int64) ([]RitaseStop, error) {
	rows, err := r.db.Query(ctx, `
		SELECT rs.id_stop, rs.id_ritase, rs.urutan,
		       CASE WHEN rs.id_implant IS NOT NULL THEN 'implant' ELSE rs.jenis_stop END AS jenis_stop,
		       rs.id_gudang, g.nama_gudang, g.tipe,
		       rs.id_seller, s.nama_seller,
		       rs.id_implant, i.nama_implant,
		       rs.id_drop_point, dp.nama_drop_point,
		       rs.keterangan,
		COALESCE(g.latitude, s.latitude, i.latitude, dp.latitude) as latitude,
		       COALESCE(g.longitude, s.longitude, i.longitude, dp.longitude) as longitude,
		       re.jumlah_koli,
		       re.jumlah_ecer,
		       re.jumlah_high_value,
		       re.durasi_detik,
		       COALESCE(re.foto_manifest_url, rs.foto_manifest_url) AS foto_manifest_url
		FROM ritase_stop rs
		LEFT JOIN gudang g ON rs.id_gudang = g.id_gudang
		LEFT JOIN seller s ON rs.id_seller = s.id_seller
		LEFT JOIN implant i ON rs.id_implant = i.id_implant
		LEFT JOIN drop_point dp ON rs.id_drop_point = dp.id_drop_point
		LEFT JOIN LATERAL (
			SELECT 
				COALESCE(MAX(ev.jumlah_koli), 0) AS jumlah_koli,
				COALESCE(MAX(ev.jumlah_ecer), 0) AS jumlah_ecer,
				COALESCE(MAX(ev.jumlah_high_value), 0) AS jumlah_high_value,
				COALESCE((
					SELECT SUM(ev2.durasi_detik)
					FROM ritase_event ev2 
					WHERE ev2.id_ritase = rs.id_ritase 
					AND ev2.status IN ('Tiba', 'Bongkar Muat Barang', 'Muat Barang', 'Bongkar Barang')
					AND (
						ev2.nama_lokasi = COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang)
						OR (ev2.nama_lokasi IS NOT NULL AND POSITION(LOWER(ev2.nama_lokasi) IN LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, ''))) > 0)
						OR (ev2.nama_lokasi IS NOT NULL AND POSITION(LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, '')) IN LOWER(ev2.nama_lokasi)) > 0)
					)
				), 0) AS durasi_detik,
				(SELECT ev2.foto_manifest_url FROM ritase_event ev2
				 WHERE ev2.id_ritase = rs.id_ritase
				   AND ev2.foto_manifest_url IS NOT NULL AND ev2.foto_manifest_url != ''
				   AND (
				     ev2.nama_lokasi = COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang)
				     OR (ev2.nama_lokasi IS NOT NULL AND POSITION(LOWER(ev2.nama_lokasi) in LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, ''))) > 0)
				     OR (ev2.nama_lokasi IS NOT NULL AND POSITION(LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, '')) in LOWER(ev2.nama_lokasi)) > 0)
				   )
				 LIMIT 1
				) AS foto_manifest_url
			FROM ritase_event ev
			WHERE ev.id_ritase = rs.id_ritase
			  AND (
			    ev.nama_lokasi = COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang)
			    OR (ev.nama_lokasi IS NOT NULL AND POSITION(LOWER(ev.nama_lokasi) in LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, ''))) > 0)
			    OR (ev.nama_lokasi IS NOT NULL AND POSITION(LOWER(COALESCE(i.nama_implant, s.nama_seller, dp.nama_drop_point, g.nama_gudang, '')) in LOWER(ev.nama_lokasi)) > 0)
			  )
		) re ON true
		WHERE rs.id_ritase = $1
		ORDER BY rs.urutan ASC
	`, idRitase)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []RitaseStop
	for rows.Next() {
		var s RitaseStop
		if err := rows.Scan(
			&s.IDStop, &s.IDRitase, &s.Urutan, &s.JenisStop,
			&s.IDGudang, &s.NamaGudang, &s.TipeGudang,
			&s.IDSeller, &s.NamaSeller,
			&s.IDImplant, &s.NamaImplant,
			&s.IDDropPoint, &s.NamaDropPoint,
			&s.Keterangan, &s.Latitude, &s.Longitude,
			&s.JumlahKoli, &s.JumlahEcer, &s.JumlahHighValue,
			&s.DurasiDetik, &s.FotoManifestURL,
		); err != nil {
			return nil, err
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

// GetRitase mengambil satu ritase + rute stops + event timeline-nya.
func (r *Repository) GetRitase(ctx context.Context, id int64) (*RitaseDetail, error) {
	rit, err := scanRitase(r.db.QueryRow(ctx, ritaseSelect+" WHERE r.id_ritase = $1", id))
	if err != nil {
		return nil, err
	}

	stops, err := r.ListStops(ctx, id)
	if err != nil {
		stops = []RitaseStop{}
	}

	events, err := r.ListEvents(ctx, id)
	if err != nil {
		events = []RitaseEvent{}
	}

	return &RitaseDetail{Ritase: *rit, Stops: stops, Events: events}, nil
}

// CreateRitase membuat penugasan baru.
func (r *Repository) CreateRitase(ctx context.Context, req CreateRitaseRequest, createdBy int64) (*Ritase, error) {
	var newID int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO ritase (kode_ritase, tanggal, id_driver, id_kendaraan, id_seller, id_drop_point, ritase_ke, total_awb, total_koli, status, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'direncanakan',$10)
		RETURNING id_ritase
	`, req.KodeRitase, req.Tanggal, req.IDDriver, req.IDKendaraan, req.IDSeller, req.IDDropPoint,
		req.RitaseKe, req.TotalAWB, req.TotalKoli, createdBy).Scan(&newID)
	if err != nil {
		return nil, err
	}
	detail, err := r.GetRitase(ctx, newID)
	if err != nil {
		return nil, err
	}
	return &detail.Ritase, nil
}

// AddEvent mencatat status baru di timeline & update status ritase.
func (r *Repository) AddEvent(ctx context.Context, idRitase int64, req UpdateStatusRequest) (*RitaseEvent, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var ev RitaseEvent
	err = tx.QueryRow(ctx, `
		INSERT INTO ritase_event (id_ritase, status, catatan, latitude, longitude, durasi_detik, jumlah_koli, jumlah_ecer, jumlah_high_value)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id_event, id_ritase, status, catatan, latitude, longitude, durasi_detik, created_at
	`, idRitase, req.Status, req.Catatan, req.Latitude, req.Longitude, req.DurasiDetik,
		req.JumlahKoli, req.JumlahEcer, req.JumlahHighValue).Scan(
		&ev.ID, &ev.IDRitase, &ev.Status, &ev.Catatan, &ev.Latitude, &ev.Longitude, &ev.DurasiDetik, &ev.CreatedAt)
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, "UPDATE ritase SET status = $1, updated_at = NOW() WHERE id_ritase = $2", req.Status, idRitase); err != nil {
		return nil, err
	}

	// Isi jam_berangkat otomatis saat status pertama kali berubah dari direncanakan
	_, _ = tx.Exec(ctx, `
		UPDATE ritase SET jam_berangkat = NOW()
		WHERE id_ritase = $1 AND jam_berangkat IS NULL AND status != 'direncanakan'
	`, idRitase)

	// Isi jam_tiba otomatis saat driver tiba atau selesai
	statusLower := strings.ToLower(req.Status)
	if strings.Contains(statusLower, "tiba") || strings.Contains(statusLower, "selesai") || strings.Contains(statusLower, "sampai") {
		_, _ = tx.Exec(ctx, `
			UPDATE ritase SET jam_tiba = NOW()
			WHERE id_ritase = $1 AND jam_tiba IS NULL
		`, idRitase)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &ev, nil
}

// UpdateMuatan memperbarui data muatan ritase.
func (r *Repository) UpdateMuatan(ctx context.Context, idRitase int64, req UpdateMuatanRequest) (*Ritase, error) {
	if _, err := r.db.Exec(ctx, `
		UPDATE ritase
		SET total_awb = COALESCE($1, total_awb),
		    total_koli = COALESCE($2, total_koli),
		    paket_tertinggal = COALESCE($3, paket_tertinggal),
		    alasan_tertinggal = COALESCE($4, alasan_tertinggal),
		    updated_at = NOW()
		WHERE id_ritase = $5
	`, req.TotalAWB, req.TotalKoli, req.PaketTertinggal, req.AlasanTertinggal, idRitase); err != nil {
		return nil, err
	}
	detail, err := r.GetRitase(ctx, idRitase)
	if err != nil {
		return nil, err
	}
	return &detail.Ritase, nil
}

// ListEvents mengambil timeline status sebuah ritase.
func (r *Repository) ListEvents(ctx context.Context, idRitase int64) ([]RitaseEvent, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id_event, id_ritase, status, catatan, latitude, longitude,
		       nama_lokasi, durasi_detik, jumlah_koli, jumlah_ecer, jumlah_high_value, created_at
		FROM ritase_event
		WHERE id_ritase = $1
		ORDER BY created_at, id_event
	`, idRitase)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []RitaseEvent
	for rows.Next() {
		var e RitaseEvent
		if err := rows.Scan(
			&e.ID, &e.IDRitase, &e.Status, &e.Catatan, &e.Latitude, &e.Longitude,
			&e.NamaLokasi, &e.DurasiDetik, &e.JumlahKoli, &e.JumlahEcer, &e.JumlahHighValue, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

/* ---------- Tracking ---------- */

func (r *Repository) ListTracking(ctx context.Context, limit int) ([]Tracking, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.Query(ctx, `
		SELECT id_tracking, id_ritase, id_kendaraan, id_driver,
		       latitude, longitude, kecepatan, arah, status, last_update
		FROM armada_tracking
		ORDER BY last_update DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Tracking
	for rows.Next() {
		var t Tracking
		if err := rows.Scan(&t.ID, &t.IDRitase, &t.IDKendaraan, &t.IDDriver,
			&t.Latitude, &t.Longitude, &t.Kecepatan, &t.Arah, &t.Status, &t.LastUpdate); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

// CreateTracking menyimpan posisi GPS terbaru.
func (r *Repository) CreateTracking(ctx context.Context, req CreateTrackingRequest) (*Tracking, error) {
	var t Tracking
	err := r.db.QueryRow(ctx, `
		INSERT INTO armada_tracking (id_ritase, id_kendaraan, id_driver, latitude, longitude, kecepatan, arah, status, jumlah_koli, jumlah_ecer, jumlah_high_value, last_update)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11, now())
		ON CONFLICT (id_kendaraan)
		DO UPDATE SET id_driver   = EXCLUDED.id_driver,
		              latitude    = EXCLUDED.latitude,
		              longitude   = EXCLUDED.longitude,
		              kecepatan   = EXCLUDED.kecepatan,
		              arah        = EXCLUDED.arah,
		              status      = EXCLUDED.status,
		              jumlah_koli        = CASE WHEN EXCLUDED.jumlah_koli > 0 THEN EXCLUDED.jumlah_koli ELSE armada_tracking.jumlah_koli END,
		              jumlah_ecer        = CASE WHEN EXCLUDED.jumlah_ecer > 0 THEN EXCLUDED.jumlah_ecer ELSE armada_tracking.jumlah_ecer END,
		              jumlah_high_value  = CASE WHEN EXCLUDED.jumlah_high_value > 0 THEN EXCLUDED.jumlah_high_value ELSE armada_tracking.jumlah_high_value END,
		              last_update = now()
		RETURNING id_tracking, id_ritase, id_kendaraan, id_driver,
		          latitude, longitude, kecepatan, arah, status, last_update
	`, req.IDRitase, req.IDKendaraan, req.IDDriver, req.Latitude, req.Longitude,
		req.Kecepatan, req.Arah, req.Status,
		req.JumlahKoli, req.JumlahEcer, req.JumlahHighValue).Scan(
		&t.ID, &t.IDRitase, &t.IDKendaraan, &t.IDDriver,
		&t.Latitude, &t.Longitude, &t.Kecepatan, &t.Arah, &t.Status, &t.LastUpdate)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListLatestTracking mengambil 1 posisi terbaru per kendaraan (data live untuk peta).
func (r *Repository) ListLatestTracking(ctx context.Context, offlineMin int, sessionHours int, sessionRequired bool) ([]TrackingLive, error) {
	offlineExpr := fmt.Sprintf("(t.last_update < now() - make_interval(mins => %d))", offlineMin)
	if sessionRequired {
		// Driver dianggap ONLINE jika salah satu terpenuhi:
		// 1. last_login masih fresh (dalam sessionHours terakhir)
		// 2. last_open masih fresh (GPS background masih aktif, meskipun last_login NULL)
		offlineExpr = fmt.Sprintf(
			"((t.last_update < now() - make_interval(mins => %d)) OR ("+
				"(u.last_login IS NULL OR u.last_login < now() - make_interval(hours => %d))"+
				" AND (u.last_open IS NULL OR u.last_open < now() - make_interval(hours => %d))"+
				"))",
			offlineMin, sessionHours, sessionHours,
		)
	}

	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT t.id_tracking, t.id_ritase, r.status,
		       TO_CHAR(r.tanggal, 'YYYY-MM-DD'),
		       TO_CHAR(r.jam_mulai, 'HH24:MI:SS'), TO_CHAR(r.jam_selesai, 'HH24:MI:SS'),
		       t.id_kendaraan, COALESCE(k.plat_nomor,''),
		       t.id_driver, COALESCE(d.nama_driver,''),
		       t.latitude, t.longitude, t.kecepatan, t.arah, t.status,
		       COALESCE(NULLIF(t.nama_lokasi, ''), re.nama_lokasi, ''),
		       COALESCE(NULLIF(COALESCE(pl.pickup_koli, 0) + COALESCE(cf.confirm_koli, 0), 0), t.jumlah_koli, re.jumlah_koli, 0),
		       COALESCE(NULLIF(COALESCE(pl.pickup_ecer, 0) + COALESCE(cf.confirm_ecer, 0), 0), t.jumlah_ecer, re.jumlah_ecer, 0),
		       COALESCE(NULLIF(COALESCE(pl.pickup_hv, 0) + COALESCE(cf.confirm_hv, 0), 0), t.jumlah_high_value, re.jumlah_high_value, 0),
		       t.last_update,
		       %s AS offline,
		       (
		           (u.last_login IS NOT NULL AND u.last_login > now() - make_interval(hours => %d))
		           OR (u.last_open IS NOT NULL AND u.last_open > now() - make_interval(hours => %d))
		           OR (t.last_update IS NOT NULL AND t.last_update > now() - interval '15 minutes')
		       ) AS session_online,
		       u.last_login, u.last_open,
	       COALESCE(u.role, 'driver') AS role_driver,
	       -- Muatan dibawa driver: input pickup sendiri + yang dikonfirmasi kapten
	       -- ke ritase ini. Fallback ke total ritase / tracking / event seperti semula.
	       COALESCE(NULLIF(COALESCE(pl.pickup_awb, 0) + COALESCE(cf.confirm_awb, 0), 0), r.total_awb, t.jumlah_koli, re.jumlah_koli, 0) AS total_awb,
	       COALESCE(cf.confirm_src_count, 0) > 0 AS has_confirmation,
	       COALESCE(gl.gateway, '') AS gateway_akhir,
	       -- Bubble mengikuti gateway akhir ritase:
	       -- - belum menuju gateway akhir: total semua koli + HV koli;
	       -- - sedang menuju gateway akhir: hanya koli gateway tersebut;
	       -- - sudah Tiba/Bongkar Barang di gateway akhir: 0.
	       CASE
	           WHEN COALESCE(gl.gateway, '') = 'JKT'
	                AND (
	                    COALESCE(evg.jkt_done, false)
	                    OR (LOWER(COALESCE(t.status, '')) IN ('tiba', 'bongkar barang') AND cur.gateway = 'JKT')
	                ) THEN 0
	           WHEN COALESCE(gl.gateway, '') = 'SEG'
	                AND (
	                    COALESCE(evg.seg_done, false)
	                    OR (LOWER(COALESCE(t.status, '')) IN ('tiba', 'bongkar barang') AND cur.gateway = 'SEG')
	                ) THEN 0
	           WHEN COALESCE(gl.gateway, '') = 'JKT'
	                AND LOWER(COALESCE(t.status, '')) LIKE 'sedang menuju%%'
	                AND cur.gateway = 'JKT' THEN
	                COALESCE(cf.confirm_koli_jkt, 0) + COALESCE(cf.confirm_koli_hv_jkt, 0)
	           WHEN COALESCE(gl.gateway, '') = 'SEG'
	                AND LOWER(COALESCE(t.status, '')) LIKE 'sedang menuju%%'
	                AND cur.gateway = 'SEG' THEN
	                COALESCE(cf.confirm_koli_seg, 0) + COALESCE(cf.confirm_koli_btn, 0) +
	                COALESCE(cf.confirm_koli_hv_seg, 0) + COALESCE(cf.confirm_koli_hv_btn, 0)
	           ELSE COALESCE(cf.confirm_koli, 0) + COALESCE(cf.confirm_koli_hv, 0)
	       END AS bubble_total
		FROM armada_tracking t
		LEFT JOIN kendaraan k ON k.id_kendaraan = t.id_kendaraan
		LEFT JOIN ritase r ON r.id_ritase = t.id_ritase
		LEFT JOIN LATERAL (
			SELECT COALESCE(
				r.id_drop_point,
				(SELECT rs.id_drop_point
				 FROM ritase_stop rs
				 WHERE rs.id_ritase = r.id_ritase AND rs.id_drop_point IS NOT NULL
				 ORDER BY rs.urutan DESC
				 LIMIT 1)
			) AS id_drop_point
		) gwp ON true
		LEFT JOIN drop_point dp ON dp.id_drop_point = gwp.id_drop_point
		LEFT JOIN LATERAL (
			SELECT CASE
				WHEN POSITION('jkt' IN LOWER(COALESCE(dp.kode_dp, ''))) > 0
				  OR POSITION('jkt' IN LOWER(COALESCE(dp.nama_drop_point, ''))) > 0 THEN 'JKT'
				WHEN POSITION('seg' IN LOWER(COALESCE(dp.kode_dp, ''))) > 0
				  OR POSITION('seg' IN LOWER(COALESCE(dp.nama_drop_point, ''))) > 0
				  OR POSITION('btn' IN LOWER(COALESCE(dp.kode_dp, ''))) > 0
				  OR POSITION('btn' IN LOWER(COALESCE(dp.nama_drop_point, ''))) > 0 THEN 'SEG'
				ELSE ''
			END AS gateway
		) gl ON true
		LEFT JOIN driver d ON d.id_driver = t.id_driver
		LEFT JOIN LATERAL (
			SELECT * FROM users WHERE id_driver = t.id_driver ORDER BY id_user DESC LIMIT 1
		) u ON true
		LEFT JOIN LATERAL (
			SELECT ev.nama_lokasi, ev.jumlah_koli, ev.jumlah_ecer, ev.jumlah_high_value
			FROM ritase_event ev
			WHERE ev.id_ritase = t.id_ritase AND (ev.jumlah_koli > 0 OR ev.jumlah_ecer > 0 OR ev.jumlah_high_value > 0)
			  AND (ev.created_at AT TIME ZONE 'UTC' AT TIME ZONE 'Asia/Jakarta')::date = current_date
			ORDER BY ev.created_at DESC, ev.id_event DESC
			LIMIT 1
		) re ON true
		LEFT JOIN LATERAL (
			WITH last_selesai AS (
				SELECT COALESCE(MAX(id_log), 0) AS max_selesai_id
				FROM driver_pickup_log
				WHERE id_user = u.id_user 
				  AND status = 'selesai'
				  AND (tanggal = CURRENT_DATE OR tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
			),
			active_logs AS (
				SELECT dpl.*
				FROM driver_pickup_log dpl, last_selesai ls
				WHERE dpl.id_user = u.id_user
				  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				  AND dpl.id_log > ls.max_selesai_id
			)
			SELECT
				COALESCE(SUM(al.jumlah_barang), 0)::int AS pickup_awb,
				COALESCE(SUM(al.koli), 0)::int AS pickup_koli,
				COALESCE(SUM(al.ecer), 0)::int AS pickup_ecer,
				COALESCE(SUM(al.high_value), 0)::int AS pickup_hv
			FROM active_logs al
		) pl ON true
		LEFT JOIN LATERAL (
			-- Muatan yang dikonfirmasi kapten ke ritase kendaraan ini hari ini (WIB).
			SELECT COALESCE(SUM(kp.jumlah_awb), 0)::int AS confirm_awb,
			       COALESCE(SUM(
			           COALESCE(kp.koli_jkt, 0) + COALESCE(kp.koli_seg, 0) + COALESCE(kp.koli_btn, 0)
			       ), 0)::int AS confirm_koli,
			       COALESCE(SUM(COALESCE(kp.koli_jkt, 0)), 0)::int AS confirm_koli_jkt,
			       COALESCE(SUM(COALESCE(kp.koli_seg, 0)), 0)::int AS confirm_koli_seg,
			       COALESCE(SUM(COALESCE(kp.koli_btn, 0)), 0)::int AS confirm_koli_btn,
			       COALESCE(SUM(
			           COALESCE(kp.koli_hv_jkt, 0) + COALESCE(kp.koli_hv_seg, 0) + COALESCE(kp.koli_hv_btn, 0)
			       ), 0)::int AS confirm_koli_hv,
			       COALESCE(SUM(COALESCE(kp.koli_hv_jkt, 0)), 0)::int AS confirm_koli_hv_jkt,
			       COALESCE(SUM(COALESCE(kp.koli_hv_seg, 0)), 0)::int AS confirm_koli_hv_seg,
			       COALESCE(SUM(COALESCE(kp.koli_hv_btn, 0)), 0)::int AS confirm_koli_hv_btn,
			       COALESCE(SUM(
			           COALESCE(kp.ecer_jkt, 0) + COALESCE(kp.ecer_seg, 0) + COALESCE(kp.ecer_btn, 0)
			       ), 0)::int AS confirm_ecer,
			       COALESCE(SUM(
			           COALESCE(kp.koli_hv_jkt, 0) + COALESCE(kp.koli_hv_seg, 0) + COALESCE(kp.koli_hv_btn, 0) +
			           COALESCE(kp.ecer_hv_jkt, 0) + COALESCE(kp.ecer_hv_seg, 0) + COALESCE(kp.ecer_hv_btn, 0) +
			           COALESCE(kp.awb_hv_jkt, 0) + COALESCE(kp.awb_hv_seg, 0) + COALESCE(kp.awb_hv_btn, 0)
			       ), 0)::int AS confirm_hv,
			       (COUNT(*) FILTER (WHERE kp.id_implant IS NOT NULL OR kp.id_gudang IS NOT NULL))::int AS confirm_src_count
			FROM konfirmasi_penjemputan kp
			WHERE kp.id_ritase = t.id_ritase
			  AND (
			      (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
			      OR LOWER(COALESCE(r.status, '')) = 'berjalan'
			  )
		) cf ON true
		LEFT JOIN LATERAL (
			SELECT ev.nama_lokasi
			FROM ritase_event ev
			WHERE ev.id_ritase = t.id_ritase
			  AND ev.nama_lokasi IS NOT NULL
			  AND ev.nama_lokasi != ''
			ORDER BY ev.created_at DESC, ev.id_event DESC
			LIMIT 1
		) le ON true
		LEFT JOIN LATERAL (
			SELECT CASE
				WHEN POSITION('jkt' IN LOWER(COALESCE(dp_cur.kode_dp, ''))) > 0
				  OR POSITION('jkt' IN LOWER(COALESCE(dp_cur.nama_drop_point, ''))) > 0 THEN 'JKT'
				WHEN POSITION('seg' IN LOWER(COALESCE(dp_cur.kode_dp, ''))) > 0
				  OR POSITION('seg' IN LOWER(COALESCE(dp_cur.nama_drop_point, ''))) > 0
				  OR POSITION('btn' IN LOWER(COALESCE(dp_cur.kode_dp, ''))) > 0
				  OR POSITION('btn' IN LOWER(COALESCE(dp_cur.nama_drop_point, ''))) > 0 THEN 'SEG'
				ELSE ''
			END AS gateway
			FROM (
				SELECT COALESCE(NULLIF(t.nama_lokasi, ''), le.nama_lokasi, '') AS loc
			) l
			JOIN drop_point dp_cur ON (
				TRIM(dp_cur.nama_drop_point) != ''
				AND l.loc != ''
				AND (
					LOWER(TRIM(dp_cur.nama_drop_point)) = LOWER(TRIM(l.loc))
					OR POSITION(LOWER(TRIM(dp_cur.nama_drop_point)) IN LOWER(l.loc)) > 0
					OR POSITION(LOWER(TRIM(l.loc)) IN LOWER(dp_cur.nama_drop_point)) > 0
				)
			)
			ORDER BY (LOWER(TRIM(dp_cur.nama_drop_point)) = LOWER(TRIM(l.loc))) DESC, dp_cur.id_drop_point
			LIMIT 1
		) cur ON true
		LEFT JOIN LATERAL (
			SELECT
				BOOL_OR(
					POSITION('jkt' IN LOWER(COALESCE(dp_ev.kode_dp, ''))) > 0
					OR POSITION('jkt' IN LOWER(COALESCE(dp_ev.nama_drop_point, ''))) > 0
				) AS jkt_done,
				BOOL_OR(
					POSITION('seg' IN LOWER(COALESCE(dp_ev.kode_dp, ''))) > 0
					OR POSITION('seg' IN LOWER(COALESCE(dp_ev.nama_drop_point, ''))) > 0
					OR POSITION('btn' IN LOWER(COALESCE(dp_ev.kode_dp, ''))) > 0
					OR POSITION('btn' IN LOWER(COALESCE(dp_ev.nama_drop_point, ''))) > 0
				) AS seg_done
			FROM ritase_event ev
			JOIN drop_point dp_ev ON (
				TRIM(dp_ev.nama_drop_point) != ''
				AND ev.nama_lokasi IS NOT NULL
				AND ev.nama_lokasi != ''
				AND (
					LOWER(TRIM(dp_ev.nama_drop_point)) = LOWER(TRIM(ev.nama_lokasi))
					OR POSITION(LOWER(TRIM(dp_ev.nama_drop_point)) IN LOWER(ev.nama_lokasi)) > 0
					OR POSITION(LOWER(TRIM(ev.nama_lokasi)) IN LOWER(dp_ev.nama_drop_point)) > 0
				)
			)
			WHERE ev.id_ritase = t.id_ritase
			  AND LOWER(ev.status) IN ('tiba', 'bongkar barang')
		) evg ON true
		ORDER BY t.last_update DESC
	`, offlineExpr, sessionHours, sessionHours))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []TrackingLive
	for rows.Next() {
		var t TrackingLive
		if err := rows.Scan(&t.ID, &t.IDRitase, &t.StatusRitase, &t.TanggalRitase, &t.JamMulai, &t.JamSelesai, &t.IDKendaraan, &t.PlatNomor,
			&t.IDDriver, &t.NamaDriver,
			&t.Latitude, &t.Longitude, &t.Kecepatan, &t.Arah, &t.Status, &t.NamaLokasi,
			&t.JumlahKoli, &t.JumlahEcer, &t.JumlahHighValue,
			&t.LastUpdate,
			&t.Offline, &t.SessionOnline, &t.LastLogin, &t.LastOpen,
			&t.RoleDriver, &t.TotalAWB, &t.HasConfirmation, &t.GatewayAkhir, &t.BubbleTotal); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

// ListSellerLocations mengambil seller yang punya koordinat (untuk peta), termasuk status log barang hari ini (dari input kapten & implan log).
func (r *Repository) ListSellerLocations(ctx context.Context) ([]SellerLocation, error) {
	rows, err := r.db.Query(ctx, `
		SELECT s.id_seller, COALESCE(s.kode_seller,''), COALESCE(s.nama_seller,''), COALESCE(s.alamat,''),
		       COALESCE(s.kota,''), COALESCE(s.pic,''), COALESCE(s.no_hp,''),
		       s.latitude, s.longitude, s.jarak_tempuh_km, s.jarak_dc_km,
		       mu.total_koli, mu.total_ecer, mu.total_hv,
		       CASE 
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
		           ELSE COALESCE(ibl.jumlah_barang, 0)
		       END AS jumlah_barang,
		       CASE 
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
		           ELSE COALESCE(ibl.koli, 0)
		       END AS koli,
		       CASE 
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_ecer
		           ELSE COALESCE(ibl.ecer, 0)
		       END AS ecer,
		       CASE 
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_hv
		           ELSE COALESCE(ibl.high_value, 0)
		       END AS high_value,
		       CASE 
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0) THEN 
		               CASE WHEN kap.taken_awb >= kap.kap_awb AND kap.taken_koli >= kap.kap_koli AND (kap.kap_awb + kap.kap_koli > 0) THEN 'sudah_diambil' ELSE 'menunggu' END
		           WHEN ibl.status IS NOT NULL THEN ibl.status
		           ELSE 'menunggu'
		       END AS status_pickup,
	       CASE 
	           WHEN kap.count_input > 0 AND kap.kap_catatan != '' THEN kap.kap_catatan
	           ELSE COALESCE(ibl.catatan, '')
	       END AS catatan_pickup,
	       -- Sisa muatan hari ini (total tampil âˆ’ sudah diambil). Dipakai peta
	       -- untuk bubble angka; GREATEST + COALESCE menjaga NULL â†’ 0.
	       GREATEST(
	           CASE
	               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
	               ELSE COALESCE(ibl.jumlah_barang, 0)
	           END - COALESCE(kap.taken_awb, 0), 0) AS sisa_barang,
	       GREATEST(
	           CASE
	               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
	               ELSE COALESCE(ibl.koli, 0)
	           END - COALESCE(kap.taken_koli, 0), 0) AS sisa_koli
		FROM seller s
		LEFT JOIN (
			SELECT rs.id_seller,
			       SUM(re.jumlah_koli) AS total_koli,
			       SUM(re.jumlah_ecer) AS total_ecer,
			       SUM(re.jumlah_high_value) AS total_hv
			FROM ritase_event re
			JOIN ritase r ON r.id_ritase = re.id_ritase
			JOIN ritase_stop rs ON rs.id_ritase = re.id_ritase AND rs.id_seller IS NOT NULL
			WHERE (r.tanggal = CURRENT_DATE OR r.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE) AND r.status != 'selesai'
			GROUP BY rs.id_seller
		) mu ON mu.id_seller = s.id_seller
		LEFT JOIN LATERAL (
			SELECT 
				COALESCE(SUM(ik.jumlah_awb), 0)::int AS kap_awb,
				COALESCE(SUM(ik.koli_jkt + ik.koli_seg + ik.koli_btn), 0)::int AS kap_koli,
				COALESCE(SUM(ik.ecer_jkt + ik.ecer_seg + ik.ecer_btn), 0)::int AS kap_ecer,
				COALESCE(SUM(ik.koli_hv_jkt + ik.koli_hv_seg + ik.koli_hv_btn + ik.ecer_hv_jkt + ik.ecer_hv_seg + ik.ecer_hv_btn + ik.awb_hv_jkt + ik.awb_hv_seg + ik.awb_hv_btn), 0)::int AS kap_hv,
				COALESCE((
					SELECT ik2.catatan FROM input_kapten ik2 
					WHERE ik2.id_seller = s.id_seller 
					  AND (ik2.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
					  AND ik2.catatan IS NOT NULL AND ik2.catatan != ''
					ORDER BY ik2.id DESC LIMIT 1
				), '') AS kap_catatan,
				(COALESCE((
					SELECT SUM(kp.jumlah_awb) FROM konfirmasi_penjemputan kp
					WHERE kp.id_seller = s.id_seller
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0) +
				COALESCE((
					SELECT SUM(dpl.jumlah_barang) FROM driver_pickup_log dpl
					WHERE (LOWER(dpl.asal_seller) = LOWER(s.nama_seller) OR LOWER(dpl.asal_seller) LIKE '%' || LOWER(s.nama_seller) || '%')
					  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				), 0))::int AS taken_awb,
				(COALESCE((
					SELECT SUM(kp.koli_jkt + kp.koli_seg + kp.koli_btn) FROM konfirmasi_penjemputan kp
					WHERE kp.id_seller = s.id_seller
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0) +
				COALESCE((
					SELECT SUM(dpl.koli) FROM driver_pickup_log dpl
					WHERE (LOWER(dpl.asal_seller) = LOWER(s.nama_seller) OR LOWER(dpl.asal_seller) LIKE '%' || LOWER(s.nama_seller) || '%')
					  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				), 0))::int AS taken_koli,
				COUNT(ik.id) AS count_input
			FROM input_kapten ik
			WHERE ik.id_seller = s.id_seller
			  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		) kap ON TRUE
		LEFT JOIN LATERAL (
			SELECT log.jumlah_barang, log.koli, log.ecer, log.high_value, log.status, log.catatan
			FROM implan_barang_log log
			WHERE log.id_seller = s.id_seller
			  AND (log.tanggal = CURRENT_DATE OR log.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
			ORDER BY log.id_log DESC
			LIMIT 1
		) ibl ON TRUE
		WHERE s.latitude IS NOT NULL AND s.longitude IS NOT NULL AND s.status = 'aktif'
		  AND COALESCE(s.is_dropper, FALSE) = FALSE
		ORDER BY s.id_seller ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []SellerLocation
	for rows.Next() {
		var s SellerLocation
		if err := rows.Scan(&s.IDSeller, &s.KodeSeller, &s.NamaSeller, &s.Alamat,
			&s.Kota, &s.PIC, &s.NoHP, &s.Latitude, &s.Longitude,
			&s.JarakTempuhKm, &s.JarakDcKm,
			&s.TotalKoli, &s.TotalEcer, &s.TotalHighValue,
			&s.JumlahBarang, &s.Koli, &s.Ecer, &s.HighValue, &s.StatusPickup, &s.CatatanPickup,
			&s.SisaBarang, &s.SisaKoli); err != nil {
			return nil, err
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

// ListImplantLocations mengambil semua implant aktif untuk peta, termasuk yang
// belum punya koordinat agar muatannya tetap bisa diagregasi ke host point.
// PIC = nama kapten (utama dulu).
func (r *Repository) ListImplantLocations(ctx context.Context) ([]ImplantLocation, error) {
	rows, err := r.db.Query(ctx, `
		SELECT i.id_implant, COALESCE(i.kode_implant,''), COALESCE(i.nama_implant,''), COALESCE(i.alamat,''),
		       COALESCE(i.kota,''), COALESCE(kapten_agg.kapten, ''), COALESCE(i.no_hp,''),
	       COALESCE(i.latitude, 0), COALESCE(i.longitude, 0),
	       (i.latitude IS NOT NULL AND i.longitude IS NOT NULL) AS has_coordinate,
	       i.jarak_tempuh_km, i.jarak_dc_km,
	       mu.total_koli, mu.total_ecer, mu.total_hv,
	       -- Muatan tampil: input kapten hari ini (kalau ada), else log implan terakhir.
	       CASE
	           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
	           ELSE COALESCE(ibl.jumlah_barang, 0)
	       END AS jumlah_barang,
	       CASE
	           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
	           ELSE COALESCE(ibl.koli, 0)
	       END AS koli,
	       CASE
	           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_ecer
	           ELSE COALESCE(ibl.ecer, 0)
	       END AS ecer,
	       CASE
	           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_hv
	           ELSE COALESCE(ibl.high_value, 0)
	       END AS high_value,
	       CASE
	           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0) THEN
	               CASE WHEN kap.taken_awb >= kap.kap_awb AND kap.taken_koli >= kap.kap_koli AND (kap.kap_awb + kap.kap_koli > 0) THEN 'sudah_diambil' ELSE 'menunggu' END
	           WHEN ibl.status IS NOT NULL THEN ibl.status
	           ELSE 'menunggu'
	       END AS status_pickup,
	       CASE
	           WHEN kap.count_input > 0 AND kap.kap_catatan != '' THEN kap.kap_catatan
	           ELSE COALESCE(ibl.catatan, '')
	       END AS catatan_pickup,
	       -- Sisa muatan hari ini (total tampil âˆ’ sudah diambil). Dipakai peta
	       -- untuk bubble angka; GREATEST + COALESCE menjaga NULL â†’ 0.
	       GREATEST(
	           CASE
	               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
	               ELSE COALESCE(ibl.jumlah_barang, 0)
	           END - COALESCE(kap.taken_awb, 0), 0) AS sisa_barang,
	       GREATEST(
	           CASE
	               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
	               ELSE COALESCE(ibl.koli, 0)
	           END - COALESCE(kap.taken_koli, 0), 0) AS sisa_koli
		FROM implant i
		LEFT JOIN (
			SELECT kim.id_implant, STRING_AGG(k.nama, ', ' ORDER BY CASE WHEN kim.peran = 'utama' THEN 0 ELSE 1 END, k.nama) AS kapten
			FROM kapten_implant_map kim
			JOIN kapten k ON k.id_user = kim.id_user
			GROUP BY kim.id_implant
		) kapten_agg ON kapten_agg.id_implant = i.id_implant
		LEFT JOIN (
			SELECT rs.id_implant,
			       SUM(re.jumlah_koli) AS total_koli,
			       SUM(re.jumlah_ecer) AS total_ecer,
			       SUM(re.jumlah_high_value) AS total_hv
			FROM ritase_event re
			JOIN ritase r ON r.id_ritase = re.id_ritase
			JOIN ritase_stop rs ON rs.id_ritase = re.id_ritase AND rs.id_implant IS NOT NULL
			WHERE (r.tanggal = CURRENT_DATE OR r.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE) AND r.status != 'selesai'
			GROUP BY rs.id_implant
		) mu ON mu.id_implant = i.id_implant
		LEFT JOIN LATERAL (
			SELECT log.jumlah_barang, log.koli, log.ecer, log.high_value, log.status, log.catatan
			FROM implan_barang_log log
			WHERE log.id_implant = i.id_implant
			  AND (log.tanggal = CURRENT_DATE OR log.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
			ORDER BY log.id_log DESC
			LIMIT 1
		) ibl ON TRUE
		LEFT JOIN LATERAL (
			SELECT
				COALESCE(SUM(ik.jumlah_awb), 0)::int AS kap_awb,
				COALESCE(SUM(ik.koli_jkt + ik.koli_seg + ik.koli_btn), 0)::int AS kap_koli,
				COALESCE(SUM(ik.ecer_jkt + ik.ecer_seg + ik.ecer_btn), 0)::int AS kap_ecer,
				COALESCE(SUM(ik.koli_hv_jkt + ik.koli_hv_seg + ik.koli_hv_btn + ik.ecer_hv_jkt + ik.ecer_hv_seg + ik.ecer_hv_btn + ik.awb_hv_jkt + ik.awb_hv_seg + ik.awb_hv_btn), 0)::int AS kap_hv,
				COALESCE((
					SELECT ik2.catatan FROM input_kapten ik2
					WHERE ik2.id_implant = i.id_implant
					  AND (ik2.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
					  AND ik2.catatan IS NOT NULL AND ik2.catatan != ''
					ORDER BY ik2.id DESC LIMIT 1
				), '') AS kap_catatan,
				(COALESCE((
					SELECT SUM(kp.jumlah_awb) FROM konfirmasi_penjemputan kp
					WHERE kp.id_implant = i.id_implant
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0) +
				COALESCE((
					SELECT SUM(dpl.jumlah_barang) FROM driver_pickup_log dpl
					WHERE LOWER(TRIM(dpl.asal_seller)) = LOWER(TRIM(i.nama_implant))
					  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				), 0))::int AS taken_awb,
				(COALESCE((
					SELECT SUM(kp.koli_jkt + kp.koli_seg + kp.koli_btn) FROM konfirmasi_penjemputan kp
					WHERE kp.id_implant = i.id_implant
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0) +
				COALESCE((
					SELECT SUM(dpl.koli) FROM driver_pickup_log dpl
					WHERE LOWER(TRIM(dpl.asal_seller)) = LOWER(TRIM(i.nama_implant))
					  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				), 0))::int AS taken_koli,
				COUNT(ik.id) AS count_input
			FROM input_kapten ik
			WHERE ik.id_implant = i.id_implant
			  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		) kap ON TRUE
		WHERE i.status = 'aktif'
		ORDER BY i.id_implant ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []ImplantLocation
	for rows.Next() {
		var im ImplantLocation
		if err := rows.Scan(&im.IDImplant, &im.KodeImplant, &im.NamaImplant, &im.Alamat,
			&im.Kota, &im.Kapten, &im.NoHP, &im.Latitude, &im.Longitude, &im.HasCoordinate,
			&im.JarakTempuhKm, &im.JarakDcKm,
			&im.TotalKoli, &im.TotalEcer, &im.TotalHighValue,
			&im.JumlahBarang, &im.Koli, &im.Ecer, &im.HighValue, &im.StatusPickup, &im.CatatanPickup,
			&im.SisaBarang, &im.SisaKoli); err != nil {
			return nil, err
		}
		items = append(items, im)
	}
	return items, rows.Err()
}

// ListImplantPoints menggabungkan implant anggota ke satu marker titik.
// Data muatan diambil dari ListImplantLocations yang sudah menghitung sisa
// per implant, lalu dijumlahkan per host point.
func (r *Repository) ListImplantPoints(ctx context.Context, implants []ImplantLocation) ([]ImplantLocation, error) {
	byID := make(map[int64]ImplantLocation, len(implants))
	for _, im := range implants {
		byID[im.IDImplant] = im
	}
	hostOf := make(map[int64]int64, len(implants))
	rows, err := r.db.Query(ctx, `
		SELECT kim.id_implant, COALESCE(kim.id_titik_implant, i.id_implant)
		FROM kapten_implant_map kim
		JOIN implant i ON i.id_implant = kim.id_implant`)
	if err == nil {
		for rows.Next() {
			var source, host int64
			if err := rows.Scan(&source, &host); err == nil && host > 0 {
				hostOf[source] = host
			}
		}
		rows.Close()
	}

	groups := make(map[int64][]int64, len(implants))
	for _, im := range implants {
		host := hostOf[im.IDImplant]
		if host == 0 {
			host = im.IDImplant
		}
		if _, ok := byID[host]; !ok {
			host = im.IDImplant
		}
		groups[host] = append(groups[host], im.IDImplant)
	}

	sumPtr := func(a, b *int) int {
		v := 0
		if a != nil {
			v += *a
		}
		if b != nil {
			v += *b
		}
		return v
	}
	intRef := func(v int) *int { return &v }

	out := make([]ImplantLocation, 0, len(groups))
	for host, members := range groups {
		base, ok := byID[host]
		if !ok || !base.HasCoordinate {
			continue
		}
		point := base
		totalAWB, totalKoli, totalEcer, totalHV, sisaAWB, sisaKoli := 0, 0, 0, 0, 0, 0
		names := make([]string, 0, len(members))
		for _, id := range members {
			m := byID[id]
			totalAWB += sumPtr(m.JumlahBarang, nil)
			totalKoli += sumPtr(m.Koli, nil)
			totalEcer += sumPtr(m.Ecer, nil)
			totalHV += sumPtr(m.HighValue, nil)
			sisaAWB += sumPtr(m.SisaBarang, nil)
			sisaKoli += sumPtr(m.SisaKoli, nil)
			names = append(names, m.NamaImplant)
		}
		sort.Strings(names)
		point.JumlahBarang = intRef(totalAWB)
		point.Koli = intRef(totalKoli)
		point.Ecer = intRef(totalEcer)
		point.HighValue = intRef(totalHV)
		point.SisaBarang = intRef(sisaAWB)
		point.SisaKoli = intRef(sisaKoli)
		point.Anggota = names
		switch {
		case (totalAWB > 0 || totalKoli > 0) && sisaAWB <= 0 && sisaKoli <= 0:
			st := "sudah_diambil"
			point.StatusPickup = &st
		case sisaAWB > 0 || sisaKoli > 0:
			st := "menunggu"
			point.StatusPickup = &st
		}
		out = append(out, point)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].NamaImplant < out[j].NamaImplant
	})
	return out, nil
}

// ListGudangLocations mengambil posisi gudang yang punya koordinat (peta),
// termasuk muatan hari ini dari input koor gudang (mirror seller/implant).
func (r *Repository) ListGudangLocations(ctx context.Context) ([]GudangPoint, error) {
	rows, err := r.db.Query(ctx, `
		SELECT g.id_gudang, COALESCE(g.nama_gudang,''), COALESCE(g.tipe,''), g.latitude, g.longitude,
		       CASE
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
		           ELSE 0
		       END AS jumlah_barang,
		       CASE
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
		           ELSE 0
		       END AS koli,
		       CASE
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_ecer
		           ELSE 0
		       END AS ecer,
		       CASE
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_hv
		           ELSE 0
		       END AS high_value,
		       CASE
		           WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0) THEN
		               CASE WHEN kap.taken_awb >= kap.kap_awb AND kap.taken_koli >= kap.kap_koli AND (kap.kap_awb + kap.kap_koli > 0) THEN 'sudah_diambil' ELSE 'menunggu' END
		           ELSE 'menunggu'
		       END AS status_pickup,
		       CASE
		           WHEN kap.count_input > 0 AND kap.kap_catatan != '' THEN kap.kap_catatan
		           ELSE ''
		       END AS catatan_pickup,
		       GREATEST(
		           CASE
		               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_awb
		               ELSE 0
		           END - COALESCE(kap.taken_awb, 0), 0) AS sisa_barang,
		       GREATEST(
		           CASE
		               WHEN kap.count_input > 0 AND (kap.kap_awb > 0 OR kap.kap_koli > 0 OR kap.kap_ecer > 0 OR kap.kap_hv > 0) THEN kap.kap_koli
		               ELSE 0
		           END - COALESCE(kap.taken_koli, 0), 0) AS sisa_koli
		FROM gudang g
		LEFT JOIN LATERAL (
			SELECT
				COALESCE(SUM(ik.jumlah_awb), 0)::int AS kap_awb,
				COALESCE(SUM(ik.koli_jkt + ik.koli_seg + ik.koli_btn), 0)::int AS kap_koli,
				COALESCE(SUM(ik.ecer_jkt + ik.ecer_seg + ik.ecer_btn), 0)::int AS kap_ecer,
				COALESCE(SUM(ik.koli_hv_jkt + ik.koli_hv_seg + ik.koli_hv_btn + ik.ecer_hv_jkt + ik.ecer_hv_seg + ik.ecer_hv_btn + ik.awb_hv_jkt + ik.awb_hv_seg + ik.awb_hv_btn), 0)::int AS kap_hv,
				COALESCE((
					SELECT ik2.catatan FROM input_kapten ik2
					WHERE ik2.id_gudang = g.id_gudang
					  AND (ik2.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
					  AND ik2.catatan IS NOT NULL AND ik2.catatan != ''
					ORDER BY ik2.id DESC LIMIT 1
				), '') AS kap_catatan,
				(COALESCE((
					SELECT SUM(kp.jumlah_awb) FROM konfirmasi_penjemputan kp
					WHERE kp.id_gudang = g.id_gudang
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0))::int AS taken_awb,
				(COALESCE((
					SELECT SUM(kp.koli_jkt + kp.koli_seg + kp.koli_btn) FROM konfirmasi_penjemputan kp
					WHERE kp.id_gudang = g.id_gudang
					  AND (kp.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
				), 0))::int AS taken_koli,
				COUNT(ik.id) AS count_input
			FROM input_kapten ik
			WHERE ik.id_gudang = g.id_gudang
			  AND (ik.created_at + interval '7 hours')::date = (now() AT TIME ZONE 'Asia/Jakarta')::date
		) kap ON TRUE
		WHERE g.latitude IS NOT NULL AND g.longitude IS NOT NULL
		ORDER BY g.id_gudang ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []GudangPoint
	for rows.Next() {
		var g GudangPoint
		if err := rows.Scan(&g.IDGudang, &g.NamaGudang, &g.Tipe, &g.Latitude, &g.Longitude,
			&g.JumlahBarang, &g.Koli, &g.Ecer, &g.HighValue, &g.StatusPickup, &g.CatatanPickup,
			&g.SisaBarang, &g.SisaKoli); err != nil {
			return nil, err
		}
		items = append(items, g)
	}
	return items, rows.Err()
}

// ListDropPoints mengambil posisi drop_point yang punya koordinat (peta).
func (r *Repository) ListDropPoints(ctx context.Context) ([]DropPointPoi, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id_drop_point, COALESCE(kode_dp,''), COALESCE(nama_drop_point,''), latitude, longitude,
		       jarak_tempuh_km, jarak_dc_km
		FROM drop_point
		WHERE latitude IS NOT NULL AND longitude IS NOT NULL
		ORDER BY id_drop_point ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []DropPointPoi
	for rows.Next() {
		var p DropPointPoi
		if err := rows.Scan(&p.IDDropPoint, &p.KodeDP, &p.NamaDP, &p.Latitude, &p.Longitude, &p.JarakTempuhKm, &p.JarakDcKm); err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (r *Repository) ListTrackingHistory(ctx context.Context, idKendaraan, idDriver int64, tanggal string) ([]TrackingCheckpoint, error) {
	query := `
		SELECT e.id_event, e.id_ritase, COALESCE(r.kode_ritase,''),
		       e.status, e.catatan, e.latitude, e.longitude,
		       e.nama_lokasi, e.durasi_detik, e.jumlah_koli, e.jumlah_ecer, e.jumlah_high_value,
		       e.created_at
		FROM ritase_event e
		JOIN ritase r ON r.id_ritase = e.id_ritase
		WHERE 1=1
	`
	var args []interface{}
	if idDriver > 0 {
		args = append(args, idDriver)
		query += " AND r.id_driver = $" + fmt.Sprint(len(args))
	} else if idKendaraan > 0 {
		args = append(args, idKendaraan)
		query += " AND r.id_kendaraan = $" + fmt.Sprint(len(args))
	}
	if tanggal != "" {
		args = append(args, tanggal)
		// Cross-midnight: return ALL events from any ritase that has â‰¥1 event on selected date.
		// This ensures trips spanning midnight show complete logs.
		if idDriver > 0 {
			args = append(args, idDriver)
			query += " AND e.id_ritase IN (" +
				"SELECT e2.id_ritase FROM ritase_event e2 " +
				"JOIN ritase r2 ON r2.id_ritase = e2.id_ritase " +
				"WHERE (e2.created_at AT TIME ZONE 'UTC' AT TIME ZONE 'Asia/Jakarta')::date = $" + fmt.Sprint(len(args)-1) +
				" AND r2.id_driver = $" + fmt.Sprint(len(args)) +
				")"
		} else if idKendaraan > 0 {
			args = append(args, idKendaraan)
			query += " AND e.id_ritase IN (" +
				"SELECT e2.id_ritase FROM ritase_event e2 " +
				"JOIN ritase r2 ON r2.id_ritase = e2.id_ritase " +
				"WHERE (e2.created_at AT TIME ZONE 'UTC' AT TIME ZONE 'Asia/Jakarta')::date = $" + fmt.Sprint(len(args)-1) +
				" AND r2.id_kendaraan = $" + fmt.Sprint(len(args)) +
				")"
		} else {
			query += " AND e.id_ritase IN (" +
				"SELECT e2.id_ritase FROM ritase_event e2 " +
				"WHERE (e2.created_at AT TIME ZONE 'UTC' AT TIME ZONE 'Asia/Jakarta')::date = $" + fmt.Sprint(len(args)) +
				")"
		}
	}
	query += " ORDER BY e.created_at DESC, e.id_event DESC"

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []TrackingCheckpoint
	for rows.Next() {
		var c TrackingCheckpoint
		if err := rows.Scan(
			&c.IDEvent, &c.IDRitase, &c.KodeRitase,
			&c.Status, &c.Catatan, &c.Latitude, &c.Longitude,
			&c.NamaLokasi, &c.DurasiDetik, &c.JumlahKoli, &c.JumlahEcer, &c.JumlahHighValue,
			&c.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

// roleLabelMuatan memetakan role user ke label tampilan pemberi konfirmasi.
func roleLabelMuatan(role string) string {
	switch role {
	case "kapten":
		return "Kapten"
	case "koor_gudang":
		return "Koor Gudang"
	case "admin":
		return "Admin"
	case "driver":
		return "Driver Reguler"
	case "driver_pickup":
		return "Driver Pickup"
	case "tower_control":
		return "Tower Control"
	case "direktur":
		return "Direktur"
	case "developer":
		return "Developer"
	default:
		if role == "" {
			return "Pengguna"
		}
		return role
	}
}

// GetMuatanDetail mengembalikan rincian muatan satu titik dalam satu ritase:
// total input yang ter-link, total terkonfirmasi, sisa, dan daftar
// konfirmasinya (beserta pemberi konfirmasi). Lokasi dikenali lewat
// ritase_stop milik ritase itu (cocok nama persis dulu, lalu mengandung).
func (r *Repository) GetMuatanDetail(ctx context.Context, idRitase int64, namaLokasi string) (*MuatanDetail, error) {
	out := &MuatanDetail{IDRitase: idRitase, NamaLokasi: namaLokasi, Konfirmasi: []MuatanKonfirmasiItem{}}

	// 1. Resolusi lokasi via stop ritase ini.
	type stopRow struct {
		jenis               string
		idSeller, idImplant *int64
		idGudang, idDrop    *int64
		nama                string
	}
	var stops []stopRow
	sRows, err := r.db.Query(ctx, `
		SELECT rs.jenis_stop, rs.id_seller, rs.id_implant, rs.id_gudang, rs.id_drop_point,
		       COALESCE(i.nama_implant, s.nama_seller, g.nama_gudang, dp.nama_drop_point, rs.keterangan, '')
		FROM ritase_stop rs
		LEFT JOIN seller s ON s.id_seller = rs.id_seller
		LEFT JOIN implant i ON i.id_implant = rs.id_implant
		LEFT JOIN gudang g ON g.id_gudang = rs.id_gudang
		LEFT JOIN drop_point dp ON dp.id_drop_point = rs.id_drop_point
		WHERE rs.id_ritase = $1
		ORDER BY rs.urutan ASC
	`, idRitase)
	if err != nil {
		return nil, err
	}
	for sRows.Next() {
		var st stopRow
		if err := sRows.Scan(&st.jenis, &st.idSeller, &st.idImplant, &st.idGudang, &st.idDrop, &st.nama); err == nil {
			stops = append(stops, st)
		}
	}
	sRows.Close()

	norm := func(s string) string {
		return strings.ToLower(strings.TrimSpace(s))
	}
	want := norm(namaLokasi)
	var matched *stopRow
	for i := range stops {
		if norm(stops[i].nama) == want && want != "" {
			matched = &stops[i]
			break
		}
	}
	if matched == nil && want != "" {
		for i := range stops {
			n := norm(stops[i].nama)
			if n != "" && (strings.Contains(n, want) || strings.Contains(want, n)) {
				matched = &stops[i]
				break
			}
		}
	}
	if matched != nil {
		var locID int64
		locJenis := matched.jenis
		switch {
		case matched.idImplant != nil && *matched.idImplant > 0:
			locJenis, locID = "implant", *matched.idImplant
		case matched.idSeller != nil && *matched.idSeller > 0:
			locJenis, locID = "seller", *matched.idSeller
		case matched.idGudang != nil && *matched.idGudang > 0:
			locJenis, locID = "gudang", *matched.idGudang
		case matched.idDrop != nil && *matched.idDrop > 0:
			locJenis, locID = "gateway", *matched.idDrop
		}
		if locID > 0 {
			out.Lokasi = &struct {
				Jenis string `json:"jenis"`
				ID    int64  `json:"id"`
				Nama  string `json:"nama"`
			}{Jenis: locJenis, ID: locID, Nama: matched.nama}
		}
	}
	if out.Lokasi == nil {
		// Lokasi tak dikenali â€” kembalikan struktur kosong yang valid.
		out.Lokasi = nil
		out.Input, out.Diambil, out.Sisa = MuatanRingkasan{}, MuatanRingkasan{}, MuatanRingkasan{}
		return out, nil
	}

	locID := out.Lokasi.ID
	locCol := map[string]string{"seller": "id_seller", "implant": "id_implant", "gudang": "id_gudang"}[out.Lokasi.Jenis]
	if locCol == "" {
		out.Lokasi = nil
		return out, nil
	}

	// 2. Daftar konfirmasi titik ini pada ritase ini.
	qKonfirmasi := fmt.Sprintf(`
		SELECT kp.id,
		       COALESCE(kp.jumlah_awb, 0),
		       COALESCE(kp.koli_jkt, 0), COALESCE(kp.koli_seg, 0), COALESCE(kp.koli_btn, 0),
		       COALESCE(kp.ecer_jkt, 0), COALESCE(kp.ecer_seg, 0), COALESCE(kp.ecer_btn, 0),
		       COALESCE(kp.koli_hv_jkt, 0), COALESCE(kp.koli_hv_seg, 0), COALESCE(kp.koli_hv_btn, 0),
		       COALESCE(kp.ecer_hv_jkt, 0), COALESCE(kp.ecer_hv_seg, 0), COALESCE(kp.ecer_hv_btn, 0),
		       COALESCE(kp.awb_hv_jkt, 0), COALESCE(kp.awb_hv_seg, 0), COALESCE(kp.awb_hv_btn, 0),
		       COALESCE(u.username, '-'), COALESCE(u.role, ''),
		       COALESCE(kp.foto_penjemputan_url, ''), COALESCE(kp.catatan, ''),
		       kp.created_at
		FROM konfirmasi_penjemputan kp
		LEFT JOIN users u ON u.id_user = kp.id_user
		WHERE kp.id_ritase = $1 AND kp.%s = $2
		ORDER BY kp.created_at ASC
	`, locCol)
	kRows, err := r.db.Query(ctx, qKonfirmasi, idRitase, locID)
	if err != nil {
		return nil, err
	}
	for kRows.Next() {
		var it MuatanKonfirmasiItem
		var username, role string
		var waktu time.Time
		if err := kRows.Scan(&it.ID, &it.JumlahAWB,
			&it.KoliJKT, &it.KoliSEG, &it.KoliBTN,
			&it.EcerJKT, &it.EcerSEG, &it.EcerBTN,
			&it.KoliHVJKT, &it.KoliHVSEG, &it.KoliHVBTN,
			&it.EcerHVJKT, &it.EcerHVSEG, &it.EcerHVBTN,
			&it.AwbHVJKT, &it.AwbHVSEG, &it.AwbHVBTN,
			&username, &role, &it.Foto, &it.Catatan, &waktu); err != nil {
			continue
		}
		it.Koli = it.KoliJKT + it.KoliSEG + it.KoliBTN
		it.Ecer = it.EcerJKT + it.EcerSEG + it.EcerBTN
		it.HV = it.KoliHVJKT + it.KoliHVSEG + it.KoliHVBTN +
			it.EcerHVJKT + it.EcerHVSEG + it.EcerHVBTN +
			it.AwbHVJKT + it.AwbHVSEG + it.AwbHVBTN
		it.Oleh = username
		it.Peran = roleLabelMuatan(role)
		it.Waktu = waktu.Format(time.RFC3339)
		out.Konfirmasi = append(out.Konfirmasi, it)
		out.Diambil.AWB += it.JumlahAWB
		out.Diambil.Koli += it.Koli
		out.Diambil.Ecer += it.Ecer
		out.Diambil.HV += it.HV
	}
	kRows.Close()

	// 3. Total input yang ter-link ke ritase + titik ini.
	qInput := fmt.Sprintf(`
		SELECT COALESCE(SUM(jumlah_awb), 0),
		       COALESCE(SUM(koli_jkt+koli_seg+koli_btn), 0),
		       COALESCE(SUM(ecer_jkt+ecer_seg+ecer_btn), 0),
		       COALESCE(SUM(koli_hv_jkt+koli_hv_seg+koli_hv_btn+ecer_hv_jkt+ecer_hv_seg+ecer_hv_btn+awb_hv_jkt+awb_hv_seg+awb_hv_btn), 0)
		FROM input_kapten
		WHERE id_ritase = $1 AND %s = $2
	`, locCol)
	_ = r.db.QueryRow(ctx, qInput, idRitase, locID).Scan(
		&out.Input.AWB, &out.Input.Koli, &out.Input.Ecer, &out.Input.HV)

	out.Sisa.AWB = out.Input.AWB - out.Diambil.AWB
	out.Sisa.Koli = out.Input.Koli - out.Diambil.Koli
	out.Sisa.Ecer = out.Input.Ecer - out.Diambil.Ecer
	out.Sisa.HV = out.Input.HV - out.Diambil.HV
	return out, nil
}

// ListGpsHistory mengembalikan seluruh titik GPS history untuk satu ritase.
func (r *Repository) ListGpsHistory(ctx context.Context, idRitase int64) ([]GpsPoint, error) {
	rows, err := r.db.Query(ctx, `
		SELECT latitude, longitude, kecepatan, created_at
		FROM armada_gps_history
		WHERE id_ritase = $1
		ORDER BY created_at ASC
	`, idRitase)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []GpsPoint
	for rows.Next() {
		var p GpsPoint
		if err := rows.Scan(&p.Latitude, &p.Longitude, &p.Kecepatan, &p.CreatedAt); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// SaveImplanBarang mencatat atau memperbarui log barang di implan.
// Dual-write: id_implant sumber baru; id_seller lama diisi bila ada padanan
// (lookup via kode) agar pembaca lama tetap jalan. Keduanya boleh NULL bila
// tak ada padanan (implant baru tanpa riwayat seller).
func (r *Repository) SaveImplanBarang(ctx context.Context, req ImplanBarangInput, createdBy string) error {
	status := req.Status
	if status == "" {
		status = "menunggu"
	}
	var idSeller, idImplant *int64
	if req.IDSeller > 0 {
		idSeller = &req.IDSeller
	}
	if req.IDImplant > 0 {
		idImplant = &req.IDImplant
		if idSeller == nil {
			var sid int64
			err := r.db.QueryRow(ctx, `
				SELECT s.id_seller FROM seller s
				JOIN implant i ON i.kode_implant = s.kode_seller
				WHERE i.id_implant = $1`, req.IDImplant).Scan(&sid)
			if err == nil {
				idSeller = &sid
			}
		}
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO implan_barang_log (id_seller, id_implant, tanggal, jumlah_barang, koli, ecer, high_value, status, catatan, created_by, updated_at)
		VALUES ($1, $2, (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE, $3, $4, $5, $6, $7, $8, $9, CURRENT_TIMESTAMP)
	`, idSeller, idImplant, req.JumlahBarang, req.Koli, req.Ecer, req.HighValue, status, req.Catatan, createdBy)
	return err
}

// GetImplanBarangHistory mengambil riwayat status barang untuk satu seller.
func (r *Repository) GetImplanBarangHistory(ctx context.Context, idSeller int64) ([]ImplanBarangLog, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id_log, id_seller, id_implant, TO_CHAR(tanggal, 'YYYY-MM-DD'), jumlah_barang, COALESCE(koli, 0), COALESCE(ecer, 0), COALESCE(high_value, 0), status,
		       COALESCE(catatan, ''), COALESCE(created_by, ''), created_at, updated_at
		FROM implan_barang_log
		WHERE id_seller = $1
		ORDER BY id_log DESC
		LIMIT 50
	`, idSeller)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []ImplanBarangLog
	for rows.Next() {
		var l ImplanBarangLog
		if err := rows.Scan(&l.ID, &l.IDSeller, &l.IDImplant, &l.Tanggal, &l.JumlahBarang, &l.Koli, &l.Ecer, &l.HighValue, &l.Status,
			&l.Catatan, &l.CreatedBy, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

// GetImplantBarangHistory mengambil riwayat status barang untuk satu implant.
func (r *Repository) GetImplantBarangHistory(ctx context.Context, idImplant int64) ([]ImplanBarangLog, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id_log, id_seller, id_implant, TO_CHAR(tanggal, 'YYYY-MM-DD'), jumlah_barang, COALESCE(koli, 0), COALESCE(ecer, 0), COALESCE(high_value, 0), status,
		       COALESCE(catatan, ''), COALESCE(created_by, ''), created_at, updated_at
		FROM implan_barang_log
		WHERE id_implant = $1
		ORDER BY id_log DESC
		LIMIT 50
	`, idImplant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []ImplanBarangLog
	for rows.Next() {
		var l ImplanBarangLog
		if err := rows.Scan(&l.ID, &l.IDSeller, &l.IDImplant, &l.Tanggal, &l.JumlahBarang, &l.Koli, &l.Ecer, &l.HighValue, &l.Status,
			&l.Catatan, &l.CreatedBy, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

// ListDriverPickups mengembalikan seluruh driver pickup beserta status muatannya hari ini (diagregasikan per driver per hari).
func (r *Repository) ListDriverPickups(ctx context.Context) ([]DriverPickupItem, error) {
	rows, err := r.db.Query(ctx, `
		SELECT 
			u.id_user,
			u.username,
			COALESCE(d.nama_driver, u.username) AS nama_driver,
			COALESCE(d.no_hp, '') AS no_hp,
			COALESCE(l.jumlah_barang, 0) AS jumlah_barang,
			COALESCE(l.koli, 0) AS koli,
			COALESCE(l.ecer, 0) AS ecer,
			COALESCE(l.high_value, 0) AS high_value,
			COALESCE(l.status, 'standby') AS status,
			COALESCE(l.catatan, '') AS catatan,
			COALESCE(l.asal_seller, '') AS asal_seller,
			(
				(u.last_login IS NOT NULL AND u.last_login > now() - interval '12 hours')
				OR (u.last_open IS NOT NULL AND u.last_open > now() - interval '12 hours')
			) AS session_online,
			u.last_login,
			l.updated_at,
			COALESCE(l.plat_nomor, '') AS plat_nomor,
			COALESCE(d.status_driver, 'aktif') AS status_driver,
			COALESCE(u.status, 'aktif') AS status_user
		FROM users u
		LEFT JOIN LATERAL (
			SELECT d.nama_driver, d.no_hp, d.status_driver
			FROM driver d
			WHERE (u.id_driver IS NOT NULL AND u.id_driver > 0 AND d.id_driver = u.id_driver)
			   OR LOWER(TRIM(d.nama_driver)) = LOWER(TRIM(u.username))
			ORDER BY 
				CASE WHEN u.id_driver IS NOT NULL AND d.id_driver = u.id_driver THEN 0 ELSE 1 END,
				d.id_driver DESC
			LIMIT 1
		) d ON TRUE
		LEFT JOIN LATERAL (
			WITH last_selesai AS (
				SELECT COALESCE(MAX(id_log), 0) AS max_selesai_id
				FROM driver_pickup_log
				WHERE id_user = u.id_user 
				  AND status = 'selesai'
				  AND (tanggal = CURRENT_DATE OR tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
			),
			active_logs AS (
				SELECT dpl.*
				FROM driver_pickup_log dpl, last_selesai ls
				WHERE dpl.id_user = u.id_user
				  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				  AND dpl.id_log > ls.max_selesai_id
			),
			latest_overall AS (
				SELECT status, catatan, updated_at, asal_seller, plat_nomor
				FROM driver_pickup_log
				WHERE id_user = u.id_user
				  AND (tanggal = CURRENT_DATE OR tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
				ORDER BY id_log DESC
				LIMIT 1
			)
			SELECT 
				COALESCE(SUM(al.jumlah_barang), 0)::int AS jumlah_barang,
				COALESCE(SUM(al.koli), 0)::int AS koli,
				COALESCE(SUM(al.ecer), 0)::int AS ecer,
				COALESCE(SUM(al.high_value), 0)::int AS high_value,
				COALESCE(
					(ARRAY_AGG(al.status ORDER BY al.id_log DESC))[1],
					(SELECT lo.status FROM latest_overall lo),
					'standby'
				) AS status,
				COALESCE(
					NULLIF(
						STRING_AGG(DISTINCT NULLIF(TRIM(CASE WHEN al.asal_seller <> 'Gudang' THEN al.asal_seller END), ''), ', '),
						''
					),
					(SELECT lo.asal_seller FROM latest_overall lo),
					'Gudang'
				) AS asal_seller,
				COALESCE(
					(ARRAY_AGG(al.catatan ORDER BY al.id_log DESC))[1],
					(SELECT lo.catatan FROM latest_overall lo),
					''
				) AS catatan,
				COALESCE(MAX(al.updated_at), (SELECT lo.updated_at FROM latest_overall lo)) AS updated_at,
				COALESCE(
					(ARRAY_AGG(al.plat_nomor ORDER BY al.id_log DESC) FILTER (WHERE al.plat_nomor IS NOT NULL AND al.plat_nomor <> ''))[1],
					(SELECT lo.plat_nomor FROM latest_overall lo),
					''
				) AS plat_nomor
			FROM active_logs al
		) l ON TRUE
		WHERE LOWER(TRIM(u.role)) = 'driver_pickup' 
		  AND LOWER(TRIM(COALESCE(u.status, 'aktif'))) NOT IN ('nonaktif', 'inactive')
		  AND LOWER(TRIM(COALESCE(d.status_driver, 'aktif'))) NOT IN ('nonaktif', 'inactive', 'off')

		UNION ALL

		SELECT 
			COALESCE(dpl.id_user, 0) AS id_user,
			LOWER(REGEXP_REPLACE(dpl.nama_driver, '[^a-zA-Z0-9]+', '_', 'g')) AS username,
			dpl.nama_driver,
			'' AS no_hp,
			COALESCE(SUM(dpl.jumlah_barang), 0)::int AS jumlah_barang,
			COALESCE(SUM(dpl.koli), 0)::int AS koli,
			COALESCE(SUM(dpl.ecer), 0)::int AS ecer,
			COALESCE(SUM(dpl.high_value), 0)::int AS high_value,
			COALESCE((ARRAY_AGG(dpl.status ORDER BY dpl.id_log DESC))[1], 'standby') AS status,
			COALESCE((ARRAY_AGG(dpl.catatan ORDER BY dpl.id_log DESC))[1], '') AS catatan,
			COALESCE(
				NULLIF(
					STRING_AGG(DISTINCT NULLIF(TRIM(CASE WHEN dpl.asal_seller <> 'Gudang' THEN dpl.asal_seller END), ''), ', '),
					''
				),
				'Gudang'
			) AS asal_seller,
			TRUE AS session_online,
			MAX(dpl.created_at) AS last_login,
			MAX(dpl.updated_at) AS updated_at,
			COALESCE((ARRAY_AGG(dpl.plat_nomor ORDER BY dpl.id_log DESC) FILTER (WHERE dpl.plat_nomor IS NOT NULL AND dpl.plat_nomor <> ''))[1], '') AS plat_nomor,
			'aktif' AS status_driver,
			'aktif' AS status_user
		FROM driver_pickup_log dpl
		WHERE (dpl.id_user IS NULL OR dpl.id_user = 0)
		  AND (dpl.tanggal = CURRENT_DATE OR dpl.tanggal = (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE)
		GROUP BY dpl.id_user, dpl.nama_driver

		ORDER BY username ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]DriverPickupItem, 0)
	for rows.Next() {
		var item DriverPickupItem
		if err := rows.Scan(
			&item.IDUser, &item.Username, &item.NamaDriver, &item.NoHP,
			&item.JumlahBarang, &item.Koli, &item.Ecer, &item.HighValue,
			&item.Status, &item.Catatan, &item.AsalSeller,
			&item.SessionOnline, &item.LastLogin, &item.UpdatedAt,
			&item.PlatNomor, &item.StatusDriver, &item.StatusUser,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// SaveDriverPickupBarang mencatat log muatan driver pickup (single).
func (r *Repository) SaveDriverPickupBarang(ctx context.Context, req DriverPickupInput, createdBy string) error {
	status := req.Status
	if status == "" {
		status = "menuju_gudang"
	}
	var userID interface{} = req.IDUser
	if req.IDUser <= 0 {
		userID = nil
	}
	plat := strings.TrimSpace(req.PlatNomor)
	if strings.TrimSpace(req.AsalSeller) != "" && !strings.EqualFold(strings.TrimSpace(req.AsalSeller), "Gudang") {
		var existingID int64
		_ = r.db.QueryRow(ctx, `
			SELECT id_log
			FROM driver_pickup_log
			WHERE ((id_user = $1 AND $1 IS NOT NULL) OR LOWER(TRIM(nama_driver)) = LOWER(TRIM($2)))
			  AND LOWER(TRIM(asal_seller)) = LOWER(TRIM($3))
			  AND jumlah_barang = $4
			  AND created_at >= NOW() - INTERVAL '10 minutes'
			ORDER BY id_log DESC
			LIMIT 1
		`, userID, req.NamaDriver, req.AsalSeller, req.JumlahBarang).Scan(&existingID)
		if existingID > 0 {
			if status == "menuju_gudang" {
				_, _ = r.db.Exec(ctx, `UPDATE driver_pickup_log SET status = 'menuju_gudang', updated_at = CURRENT_TIMESTAMP WHERE id_log = $1`, existingID)
			}
			return nil
		}
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO driver_pickup_log (id_user, nama_driver, plat_nomor, tanggal, jumlah_barang, koli, ecer, high_value, status, catatan, asal_seller, foto_url, created_by, updated_at)
		VALUES ($1, $2, $3, (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE, $4, $5, $6, $7, $8, $9, $10, $11, $12, CURRENT_TIMESTAMP)
	`, userID, req.NamaDriver, plat, req.JumlahBarang, req.Koli, req.Ecer, req.HighValue, status, req.Catatan, req.AsalSeller, req.FotoURL, createdBy)
	return err
}

// SaveDriverPickupBatch mencatat banyak seller sekaligus untuk satu driver pickup.
func (r *Repository) SaveDriverPickupBatch(ctx context.Context, req DriverPickupBatchInput, createdBy string) error {
	if len(req.Items) == 0 {
		return nil
	}
	status := req.Status
	if status == "" {
		status = "menuju_gudang"
	}
	var userID interface{} = req.IDUser
	if req.IDUser <= 0 {
		userID = nil
	}
	plat := strings.TrimSpace(req.PlatNomor)

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, item := range req.Items {
		seller := strings.TrimSpace(item.AsalSeller)
		if seller == "" && item.JumlahBarang <= 0 {
			continue
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO driver_pickup_log (id_user, nama_driver, plat_nomor, tanggal, jumlah_barang, koli, ecer, high_value, status, catatan, asal_seller, foto_url, created_by, updated_at)
			VALUES ($1, $2, $3, (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE, $4, $5, $6, $7, $8, $9, $10, $11, $12, CURRENT_TIMESTAMP)
		`, userID, req.NamaDriver, plat, item.JumlahBarang, item.Koli, item.Ecer, item.HighValue, status, req.Catatan, seller, item.FotoURL, createdBy)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// ListAllDriverPickupHistory mengambil seluruh riwayat muatan driver pickup dengan filter tanggal dan driver opsional.
func (r *Repository) ListAllDriverPickupHistory(ctx context.Context, idUser int64, startDate, endDate, status string, limit int) ([]DriverPickupLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}

	query := `
		SELECT id_log, id_user, nama_driver, COALESCE(plat_nomor, ''), TO_CHAR(tanggal, 'YYYY-MM-DD'), jumlah_barang, COALESCE(koli, 0), COALESCE(ecer, 0), COALESCE(high_value, 0), status,
		       COALESCE(catatan, ''), COALESCE(asal_seller, ''), COALESCE(foto_url, ''), COALESCE(created_by, ''), created_at, updated_at
		FROM driver_pickup_log
		WHERE 1=1
	`
	args := []interface{}{}
	argIdx := 1

	if idUser > 0 {
		query += fmt.Sprintf(" AND id_user = $%d", argIdx)
		args = append(args, idUser)
		argIdx++
	}
	if startDate != "" {
		query += fmt.Sprintf(" AND tanggal >= $%d::DATE", argIdx)
		args = append(args, startDate)
		argIdx++
	}
	if endDate != "" {
		query += fmt.Sprintf(" AND tanggal <= $%d::DATE", argIdx)
		args = append(args, endDate)
		argIdx++
	}
	if status != "" && status != "all" {
		query += fmt.Sprintf(" AND LOWER(status) = LOWER($%d)", argIdx)
		args = append(args, status)
		argIdx++
	}

	query += fmt.Sprintf(" ORDER BY id_log DESC LIMIT $%d", argIdx)
	args = append(args, limit)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []DriverPickupLog
	for rows.Next() {
		var l DriverPickupLog
		if err := rows.Scan(&l.ID, &l.IDUser, &l.NamaDriver, &l.PlatNomor, &l.Tanggal, &l.JumlahBarang, &l.Koli, &l.Ecer, &l.HighValue, &l.Status,
			&l.Catatan, &l.AsalSeller, &l.FotoURL, &l.CreatedBy, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

// GetDriverPickupHistory mengambil riwayat muatan untuk satu driver pickup.
func (r *Repository) GetDriverPickupHistory(ctx context.Context, idUser int64, tanggal string) ([]DriverPickupLog, error) {
	var rows pgx.Rows
	var err error
	if tanggal != "" {
		rows, err = r.db.Query(ctx, `
			SELECT id_log, id_user, nama_driver, COALESCE(plat_nomor, ''), TO_CHAR(tanggal, 'YYYY-MM-DD'), jumlah_barang, COALESCE(koli, 0), COALESCE(ecer, 0), COALESCE(high_value, 0), status,
			       COALESCE(catatan, ''), COALESCE(asal_seller, ''), COALESCE(foto_url, ''), COALESCE(created_by, ''), created_at, updated_at
			FROM driver_pickup_log
			WHERE id_user = $1 AND tanggal = $2::DATE
			ORDER BY id_log DESC
			LIMIT 100
		`, idUser, tanggal)
	} else {
		rows, err = r.db.Query(ctx, `
			SELECT id_log, id_user, nama_driver, COALESCE(plat_nomor, ''), TO_CHAR(tanggal, 'YYYY-MM-DD'), jumlah_barang, COALESCE(koli, 0), COALESCE(ecer, 0), COALESCE(high_value, 0), status,
			       COALESCE(catatan, ''), COALESCE(asal_seller, ''), COALESCE(foto_url, ''), COALESCE(created_by, ''), created_at, updated_at
			FROM driver_pickup_log
			WHERE id_user = $1
			ORDER BY id_log DESC
			LIMIT 50
		`, idUser)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []DriverPickupLog
	for rows.Next() {
		var l DriverPickupLog
		if err := rows.Scan(&l.ID, &l.IDUser, &l.NamaDriver, &l.PlatNomor, &l.Tanggal, &l.JumlahBarang, &l.Koli, &l.Ecer, &l.HighValue, &l.Status,
			&l.Catatan, &l.AsalSeller, &l.FotoURL, &l.CreatedBy, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}
