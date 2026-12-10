package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

// ──────── Driver ────────

func (r *Repository) ListDriver(ctx context.Context) ([]Driver, error) {
	rows, err := r.db.Query(ctx, `
		SELECT d.id_driver, d.nama_driver, d.no_hp, d.no_sim, d.jenis_sim, d.jabatan,
		       COALESCE(d.tipe_driver, 'reguler'), d.status_driver,
		       d.created_at, d.created_by, COALESCE(u1.username, ''),
		       d.updated_at, d.updated_by, COALESCE(u2.username, '')
		FROM driver d
		LEFT JOIN users u1 ON u1.id_user = d.created_by
		LEFT JOIN users u2 ON u2.id_user = d.updated_by
		ORDER BY d.id_driver`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Driver
	for rows.Next() {
		var d Driver
		if err := rows.Scan(&d.ID, &d.NamaDriver, &d.NoHP, &d.NoSIM, &d.JenisSIM, &d.Jabatan, &d.TipeDriver,
			&d.StatusDriver, &d.CreatedAt, &d.CreatedBy, &d.CreatedByName, &d.UpdatedAt, &d.UpdatedBy, &d.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}

func (r *Repository) CreateDriver(ctx context.Context, req DriverRequest, createdBy int64) (int64, error) {
	tipe := req.TipeDriver
	if tipe != "pickup" {
		tipe = "reguler"
	}
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO driver (nama_driver, no_hp, no_sim, jenis_sim, jabatan, tipe_driver, status_driver, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id_driver`,
		req.NamaDriver, req.NoHP, req.NoSIM, req.JenisSIM, req.Jabatan, tipe, req.StatusDriver, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateDriver(ctx context.Context, id int64, req DriverRequest, updatedBy int64) error {
	var tipe *string
	if req.TipeDriver == "pickup" || req.TipeDriver == "reguler" {
		tipe = &req.TipeDriver
	}
	_, err := r.db.Exec(ctx, `
		UPDATE driver SET nama_driver=$1, no_hp=$2, no_sim=$3, jenis_sim=$4, jabatan=$5,
		                  tipe_driver=COALESCE($6, tipe_driver), status_driver=$7,
		                  updated_at=NOW(), updated_by=$8
		WHERE id_driver=$9`,
		req.NamaDriver, req.NoHP, req.NoSIM, req.JenisSIM, req.Jabatan, tipe, req.StatusDriver, updatedBy, id,
	)
	if err == nil && req.StatusDriver != "" {
		_, _ = r.db.Exec(ctx, `
			UPDATE users SET status=$1, updated_at=NOW(), updated_by=$2
			WHERE id_driver=$3 AND LOWER(TRIM(COALESCE(role, ''))) IN ('driver', 'driver_pickup')`,
			req.StatusDriver, updatedBy, id)
	}
	return err
}

func (r *Repository) DeleteDriver(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE driver SET status_driver='nonaktif' WHERE id_driver=$1`, id)
	if err == nil {
		_, _ = r.db.Exec(ctx, `
			UPDATE users SET status='nonaktif', updated_at=NOW()
			WHERE id_driver=$1 AND LOWER(TRIM(COALESCE(role, ''))) IN ('driver', 'driver_pickup')`, id)
	}
	return err
}

// ──────── Kendaraan ────────

func (r *Repository) ListKendaraan(ctx context.Context) ([]Kendaraan, error) {
	rows, err := r.db.Query(ctx, `
		SELECT k.id_kendaraan, k.plat_nomor, k.jenis_kendaraan, k.kapasitas_kg, k.kapasitas_koli, k.status_kendaraan,
		       k.created_at, k.created_by, COALESCE(u1.username, ''),
		       k.updated_at, k.updated_by, COALESCE(u2.username, '')
		FROM kendaraan k
		LEFT JOIN users u1 ON u1.id_user = k.created_by
		LEFT JOIN users u2 ON u2.id_user = k.updated_by
		ORDER BY k.id_kendaraan`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Kendaraan
	for rows.Next() {
		var k Kendaraan
		if err := rows.Scan(&k.ID, &k.PlatNomor, &k.JenisKendaraan, &k.KapasitasKg, &k.KapasitasKoli, &k.StatusKendaraan,
			&k.CreatedAt, &k.CreatedBy, &k.CreatedByName, &k.UpdatedAt, &k.UpdatedBy, &k.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, k)
	}
	return items, rows.Err()
}

func (r *Repository) CreateKendaraan(ctx context.Context, req KendaraanRequest, createdBy int64) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO kendaraan (plat_nomor, jenis_kendaraan, kapasitas_kg, kapasitas_koli, status_kendaraan, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id_kendaraan`,
		req.PlatNomor, req.JenisKendaraan, req.KapasitasKg, req.KapasitasKoli, req.StatusKendaraan, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateKendaraan(ctx context.Context, id int64, req KendaraanRequest, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE kendaraan SET plat_nomor=$1, jenis_kendaraan=$2, kapasitas_kg=$3, kapasitas_koli=$4, status_kendaraan=$5,
		                     updated_at=NOW(), updated_by=$6
		WHERE id_kendaraan=$7`,
		req.PlatNomor, req.JenisKendaraan, req.KapasitasKg, req.KapasitasKoli, req.StatusKendaraan, updatedBy, id,
	)
	return err
}

func (r *Repository) DeleteKendaraan(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE kendaraan SET status_kendaraan='nonaktif' WHERE id_kendaraan=$1`, id)
	return err
}

// ──────── Seller ────────

func (r *Repository) ListSeller(ctx context.Context) ([]Seller, error) {
	rows, err := r.db.Query(ctx, `
		SELECT s.id_seller, s.kode_seller, s.nama_seller, s.alamat, s.kota, s.area, s.pic, s.no_hp,
		       s.forecast_harian, s.status, COALESCE(s.is_dropper, FALSE), s.latitude, s.longitude,
		       s.created_at, s.created_by, COALESCE(u1.username, ''),
		       s.updated_at, s.updated_by, COALESCE(u2.username, '')
		FROM seller s
		LEFT JOIN users u1 ON u1.id_user = s.created_by
		LEFT JOIN users u2 ON u2.id_user = s.updated_by
		ORDER BY s.id_seller`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Seller
	for rows.Next() {
		var s Seller
		if err := rows.Scan(&s.ID, &s.KodeSeller, &s.NamaSeller, &s.Alamat, &s.Kota,
			&s.Area, &s.Pic, &s.NoHP, &s.ForecastHarian, &s.Status, &s.IsDropper, &s.Latitude, &s.Longitude,
			&s.CreatedAt, &s.CreatedBy, &s.CreatedByName, &s.UpdatedAt, &s.UpdatedBy, &s.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

func (r *Repository) CheckKodeSellerExists(ctx context.Context, kode string, excludeID int64) (bool, error) {
	var count int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM seller WHERE LOWER(TRIM(kode_seller)) = LOWER(TRIM($1)) AND id_seller != $2`, kode, excludeID).Scan(&count)
	return count > 0, err
}

func (r *Repository) CreateSeller(ctx context.Context, req SellerRequest, createdBy int64) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO seller (kode_seller, nama_seller, alamat, kota, area, pic, no_hp, forecast_harian, status, is_dropper, latitude, longitude, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id_seller`,
		req.KodeSeller, req.NamaSeller, req.Alamat, req.Kota, req.Area, req.Pic,
		req.NoHP, req.ForecastHarian, req.Status, req.IsDropper, req.Latitude, req.Longitude, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateSeller(ctx context.Context, id int64, req SellerRequest, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE seller SET kode_seller=$1, nama_seller=$2, alamat=$3, kota=$4, area=$5,
		       pic=$6, no_hp=$7, forecast_harian=$8, status=$9, is_dropper=$10,
		       latitude=$11, longitude=$12, updated_at=NOW(), updated_by=$13
		WHERE id_seller=$14`,
		req.KodeSeller, req.NamaSeller, req.Alamat, req.Kota, req.Area, req.Pic,
		req.NoHP, req.ForecastHarian, req.Status, req.IsDropper, req.Latitude, req.Longitude, updatedBy, id,
	)
	return err
}

func (r *Repository) DeleteSeller(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE seller SET status='nonaktif' WHERE id_seller=$1`, id)
	return err
}

// ──────── Implant (master lokasi implant, terpisah dari seller) ────────

func (r *Repository) ListImplant(ctx context.Context) ([]Implant, error) {
	rows, err := r.db.Query(ctx, `
		SELECT i.id_implant, i.kode_implant, i.nama_implant, i.alamat, i.kota, i.area, i.no_hp,
		       i.jam_mulai_pickup::text, i.jam_selesai_pickup::text,
		       i.forecast_harian, i.status, i.latitude, i.longitude,
		       i.jarak_tempuh_km, i.jarak_dc_km, COALESCE(i.jumlah_manpower, 0),
		       i.created_at, i.updated_at
		FROM implant i
		ORDER BY i.id_implant`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Implant
	for rows.Next() {
		var im Implant
		if err := rows.Scan(&im.ID, &im.KodeImplant, &im.NamaImplant, &im.Alamat, &im.Kota,
			&im.Area, &im.NoHP, &im.JamMulaiPickup, &im.JamSelesaiPickup,
			&im.ForecastHarian, &im.Status, &im.Latitude, &im.Longitude,
			&im.JarakTempuhKm, &im.JarakDcKm, &im.JumlahManpower,
			&im.CreatedAt, &im.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, im)
	}
	return items, rows.Err()
}

func (r *Repository) CreateImplant(ctx context.Context, req ImplantRequest) (int64, error) {
	var manpower *int64 = req.JumlahManpower
	var zero int64
	if manpower == nil {
		zero = 0
		manpower = &zero
	}
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO implant (kode_implant, nama_implant, alamat, kota, area, no_hp,
		                     jam_mulai_pickup, jam_selesai_pickup, forecast_harian, status,
		                     latitude, longitude, jarak_tempuh_km, jarak_dc_km, jumlah_manpower)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id_implant`,
		req.KodeImplant, req.NamaImplant, req.Alamat, req.Kota, req.Area, req.NoHP,
		req.JamMulaiPickup, req.JamSelesaiPickup, req.ForecastHarian, req.Status,
		req.Latitude, req.Longitude, req.JarakTempuhKm, req.JarakDcKm, manpower,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateImplant(ctx context.Context, id int64, req ImplantRequest) error {
	var manpower *int64 = req.JumlahManpower
	var zero int64
	if manpower == nil {
		zero = 0
		manpower = &zero
	}
	_, err := r.db.Exec(ctx, `
		UPDATE implant SET kode_implant=$1, nama_implant=$2, alamat=$3, kota=$4, area=$5,
		       no_hp=$6, jam_mulai_pickup=$7, jam_selesai_pickup=$8, forecast_harian=$9, status=$10,
		       latitude=$11, longitude=$12, jarak_tempuh_km=$13, jarak_dc_km=$14, jumlah_manpower=$15,
		       updated_at=NOW()
		WHERE id_implant=$16`,
		req.KodeImplant, req.NamaImplant, req.Alamat, req.Kota, req.Area, req.NoHP,
		req.JamMulaiPickup, req.JamSelesaiPickup, req.ForecastHarian, req.Status,
		req.Latitude, req.Longitude, req.JarakTempuhKm, req.JarakDcKm, manpower, id,
	)
	return err
}

func (r *Repository) DeleteImplant(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE implant SET status='nonaktif', updated_at=NOW() WHERE id_implant=$1`, id)
	return err
}

// ──────── Gudang ────────

func (r *Repository) ListGudang(ctx context.Context) ([]Gudang, error) {
	rows, err := r.db.Query(ctx, `
		SELECT g.id_gudang, g.nama_gudang, g.alamat, g.kota, g.latitude, g.longitude, g.status,
		       g.created_at, g.created_by, COALESCE(u1.username, ''),
		       g.updated_at, g.updated_by, COALESCE(u2.username, '')
		FROM gudang g
		LEFT JOIN users u1 ON u1.id_user = g.created_by
		LEFT JOIN users u2 ON u2.id_user = g.updated_by
		ORDER BY g.id_gudang`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Gudang
	for rows.Next() {
		var g Gudang
		if err := rows.Scan(&g.ID, &g.NamaGudang, &g.Alamat, &g.Kota, &g.Latitude, &g.Longitude, &g.Status,
			&g.CreatedAt, &g.CreatedBy, &g.CreatedByName, &g.UpdatedAt, &g.UpdatedBy, &g.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, g)
	}
	return items, rows.Err()
}

func (r *Repository) CreateGudang(ctx context.Context, req GudangRequest, createdBy int64) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO gudang (nama_gudang, alamat, kota, latitude, longitude, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id_gudang`,
		req.NamaGudang, req.Alamat, req.Kota, req.Latitude, req.Longitude, req.Status, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateGudang(ctx context.Context, id int64, req GudangRequest, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE gudang SET nama_gudang=$1, alamat=$2, kota=$3, latitude=$4, longitude=$5, status=$6,
		                  updated_at=NOW(), updated_by=$7
		WHERE id_gudang=$8`,
		req.NamaGudang, req.Alamat, req.Kota, req.Latitude, req.Longitude, req.Status, updatedBy, id,
	)
	return err
}

func (r *Repository) DeleteGudang(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE gudang SET status='nonaktif' WHERE id_gudang=$1`, id)
	return err
}

// ──────── User ────────

func (r *Repository) ListUser(ctx context.Context) ([]User, error) {
	rows, err := r.db.Query(ctx, `
		SELECT u.id_user, u.username,
		       COALESCE(NULLIF(d.nama_driver, ''), NULLIF(kp.nama, ''), NULLIF(k.nama, ''), NULLIF(kg.nama, ''), u.username) AS name,
		       u.role, u.id_driver, u.karyawan_id, u.id_koor_gudang, COALESCE(u.must_set_password, false),
		       CASE WHEN u.last_login IS NOT NULL AND u.last_login > now() - interval '30 minutes' THEN true ELSE false END AS is_active,
		       COALESCE(u.status, 'aktif') AS status,
		       u.created_at, u.created_by, COALESCE(uc.username, ''),
		       u.updated_at, u.updated_by, COALESCE(uu.username, '')
		FROM users u
		LEFT JOIN driver d ON d.id_driver = u.id_driver
		LEFT JOIN kapten kp ON kp.id_user = u.id_user
		LEFT JOIN karyawan k ON k.id_karyawan = u.karyawan_id
		LEFT JOIN koordinator_gudang kg ON kg.id_koor_gudang = u.id_koor_gudang
		LEFT JOIN users uc ON uc.id_user = u.created_by
		LEFT JOIN users uu ON uu.id_user = u.updated_by
		ORDER BY u.id_user`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.IDDriver, &u.KaryawanID, &u.IDKoorGudang,
			&u.MustSetPassword, &u.IsActive, &u.Status,
			&u.CreatedAt, &u.CreatedBy, &u.CreatedByName, &u.UpdatedAt, &u.UpdatedBy, &u.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

func (r *Repository) CreateUser(ctx context.Context, req UserRequest, passwordHash string, createdBy int64) (int64, error) {
	status := req.Status
	if status == "" {
		status = "aktif"
	}
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO users (username, password, role, id_driver, karyawan_id, id_koor_gudang, status, must_set_password, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, false, $8) RETURNING id_user`,
		req.Username, passwordHash, req.Role, req.IDDriver, req.KaryawanID, req.IDKoorGudang, status, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateUserRole(ctx context.Context, id int64, role string, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET role=$1, updated_at=NOW(), updated_by=$2 WHERE id_user=$3`, role, updatedBy, id)
	return err
}

func (r *Repository) UpdateUserStatus(ctx context.Context, id int64, status string, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET status=$1, updated_at=NOW(), updated_by=$2 WHERE id_user=$3`, status, updatedBy, id)
	if err == nil {
		_, _ = r.db.Exec(ctx, `
			UPDATE driver 
			SET status_driver=$1, updated_at=NOW(), updated_by=$2 
			WHERE id_driver=(SELECT id_driver FROM users WHERE id_user=$3 AND id_driver IS NOT NULL)
		`, status, updatedBy, id)
	}
	return err
}

func (r *Repository) ResetPassword(ctx context.Context, id int64, passwordHash string, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET password=$1, updated_at=NOW(), updated_by=$2 WHERE id_user=$3`, passwordHash, updatedBy, id)
	return err
}

func (r *Repository) DeleteUser(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `DELETE FROM users WHERE id_user=$1`, id)
	return err
}

// UserExists checks if username already exists.
func (r *Repository) UserExists(ctx context.Context, username string) (bool, error) {
	var count int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(username) = LOWER($1)`, username).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// ──────── Karyawan (master pegawai kantor) ────────

func (r *Repository) ListKaryawan(ctx context.Context, peran string) ([]Karyawan, error) {
	rows, err := r.db.Query(ctx, `
		SELECT k.id_karyawan, k.nik, k.nama, k.jabatan, k.penempatan, k.tempat_penugasan, k.shift,
		       COALESCE(k.peran, ''), COALESCE(NULLIF(k.status, ''), 'aktif'),
		       (SELECT u.id_user FROM users u WHERE u.karyawan_id = k.id_karyawan LIMIT 1)
		FROM karyawan k
		WHERE ($1 = '' OR k.peran = $1)
		ORDER BY k.id_karyawan`, peran)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Karyawan
	for rows.Next() {
		var k Karyawan
		if err := rows.Scan(&k.ID, &k.NIK, &k.Nama, &k.Jabatan, &k.Penempatan, &k.TempatPenugasan,
			&k.Shift, &k.Peran, &k.Status, &k.IDUser); err != nil {
			return nil, err
		}
		items = append(items, k)
	}
	return items, rows.Err()
}

func (r *Repository) CreateKaryawan(ctx context.Context, req KaryawanRequest, createdBy int64) (int64, error) {
	status := req.Status
	if status == "" {
		status = "aktif"
	}
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO karyawan (nik, nama, jabatan, penempatan, tempat_penugasan, shift, peran, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id_karyawan`,
		req.NIK, req.Nama, req.Jabatan, req.Penempatan, req.TempatPenugasan, req.Shift, req.Peran, status,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateKaryawan(ctx context.Context, id int64, req KaryawanRequest, updatedBy int64) error {
	status := req.Status
	if status == "" {
		status = "aktif"
	}
	_, err := r.db.Exec(ctx, `
		UPDATE karyawan SET nik=COALESCE($1, nik), nama=$2, jabatan=$3, penempatan=$4, tempat_penugasan=$5,
		                    shift=$6, peran=$7, status=$8
		WHERE id_karyawan=$9`,
		req.NIK, req.Nama, req.Jabatan, req.Penempatan, req.TempatPenugasan, req.Shift, req.Peran, status, id,
	)
	return err
}

func (r *Repository) DeleteKaryawan(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE karyawan SET status='nonaktif' WHERE id_karyawan=$1`, id)
	return err
}

// ──────── Koordinator Gudang ────────

func (r *Repository) ListKoordinatorGudang(ctx context.Context) ([]KoordinatorGudang, error) {
	rows, err := r.db.Query(ctx, `
		SELECT kg.id_koor_gudang, kg.nama, kg.no_hp, kg.id_gudang, COALESCE(g.nama_gudang, ''),
		       COALESCE(NULLIF(kg.status, ''), 'aktif'),
		       kg.created_at, kg.created_by, COALESCE(u1.username, ''),
		       kg.updated_at, kg.updated_by, COALESCE(u2.username, ''),
		       (SELECT u.id_user FROM users u WHERE u.id_koor_gudang = kg.id_koor_gudang LIMIT 1)
		FROM koordinator_gudang kg
		LEFT JOIN gudang g ON g.id_gudang = kg.id_gudang
		LEFT JOIN users u1 ON u1.id_user = kg.created_by
		LEFT JOIN users u2 ON u2.id_user = kg.updated_by
		ORDER BY kg.id_koor_gudang`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []KoordinatorGudang
	for rows.Next() {
		var kg KoordinatorGudang
		if err := rows.Scan(&kg.ID, &kg.Nama, &kg.NoHP, &kg.IDGudang, &kg.NamaGudang, &kg.Status,
			&kg.CreatedAt, &kg.CreatedBy, &kg.CreatedByName, &kg.UpdatedAt, &kg.UpdatedBy, &kg.UpdatedByName,
			&kg.IDUser); err != nil {
			return nil, err
		}
		items = append(items, kg)
	}
	return items, rows.Err()
}

func (r *Repository) CreateKoordinatorGudang(ctx context.Context, req KoordinatorGudangRequest, createdBy int64) (int64, error) {
	status := req.Status
	if status == "" {
		status = "aktif"
	}
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO koordinator_gudang (nama, no_hp, id_gudang, status, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING id_koor_gudang`,
		req.Nama, req.NoHP, req.IDGudang, status, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateKoordinatorGudang(ctx context.Context, id int64, req KoordinatorGudangRequest, updatedBy int64) error {
	status := req.Status
	if status == "" {
		status = "aktif"
	}
	_, err := r.db.Exec(ctx, `
		UPDATE koordinator_gudang SET nama=$1, no_hp=$2, id_gudang=$3, status=$4,
		                              updated_at=NOW(), updated_by=$5
		WHERE id_koor_gudang=$6`,
		req.Nama, req.NoHP, req.IDGudang, status, updatedBy, id,
	)
	return err
}

func (r *Repository) DeleteKoordinatorGudang(ctx context.Context, id int64, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE koordinator_gudang SET status='nonaktif', updated_at=NOW(), updated_by=$2
		WHERE id_koor_gudang=$1`, id, updatedBy)
	return err
}

// ──────── Aktor yang belum punya akun ────────

func (r *Repository) ListLinkableActors(ctx context.Context, role string) ([]LinkableActor, error) {
	var query string
	var arg any
	switch role {
	case "admin", "developer", "direktur", "tower_control":
		query = `
			SELECT k.id_karyawan, k.nama
			FROM karyawan k
			LEFT JOIN users u ON u.karyawan_id = k.id_karyawan
			WHERE k.peran = $1 AND COALESCE(NULLIF(k.status, ''), 'aktif') = 'aktif' AND u.id_user IS NULL
			ORDER BY k.id_karyawan`
		arg = role
	case "koor_gudang":
		query = `
			SELECT kg.id_koor_gudang, kg.nama
			FROM koordinator_gudang kg
			LEFT JOIN users u ON u.id_koor_gudang = kg.id_koor_gudang
			WHERE COALESCE(NULLIF(kg.status, ''), 'aktif') = 'aktif' AND u.id_user IS NULL
			ORDER BY kg.id_koor_gudang`
	case "driver", "driver_pickup":
		tipe := "reguler"
		if role == "driver_pickup" {
			tipe = "pickup"
		}
		query = `
			SELECT d.id_driver, d.nama_driver
			FROM driver d
			LEFT JOIN users u ON u.id_driver = d.id_driver
			WHERE COALESCE(d.tipe_driver, 'reguler') = $1
			  AND COALESCE(d.status_driver, '') <> 'nonaktif'
			  AND u.id_user IS NULL
			ORDER BY d.id_driver`
		arg = tipe
	case "kapten":
		query = `
			SELECT u.id_user, k.nama
			FROM kapten k
			JOIN users u ON u.id_user = k.id_user
			WHERE COALESCE(u.must_set_password, false) = true
			ORDER BY k.id_kapten`
	default:
		return []LinkableActor{}, nil
	}

	var rows pgx.Rows
	var err error
	if arg != nil {
		rows, err = r.db.Query(ctx, query, arg)
	} else {
		rows, err = r.db.Query(ctx, query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []LinkableActor
	for rows.Next() {
		var a LinkableActor
		if err := rows.Scan(&a.ID, &a.Nama); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func (r *Repository) LinkableKaryawan(ctx context.Context, peran string, id int64) (string, error) {
	var nama string
	err := r.db.QueryRow(ctx, `
		SELECT k.nama FROM karyawan k
		LEFT JOIN users u ON u.karyawan_id = k.id_karyawan
		WHERE k.id_karyawan = $1 AND k.peran = $2
		  AND COALESCE(NULLIF(k.status, ''), 'aktif') = 'aktif' AND u.id_user IS NULL`, id, peran).Scan(&nama)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrActorNotAvailable
	}
	return nama, err
}

func (r *Repository) LinkableKoordinatorGudang(ctx context.Context, id int64) (string, error) {
	var nama string
	err := r.db.QueryRow(ctx, `
		SELECT kg.nama FROM koordinator_gudang kg
		LEFT JOIN users u ON u.id_koor_gudang = kg.id_koor_gudang
		WHERE kg.id_koor_gudang = $1
		  AND COALESCE(NULLIF(kg.status, ''), 'aktif') = 'aktif' AND u.id_user IS NULL`, id).Scan(&nama)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrActorNotAvailable
	}
	return nama, err
}

func (r *Repository) LinkableDriver(ctx context.Context, id int64, tipe string) (string, error) {
	var nama string
	err := r.db.QueryRow(ctx, `
		SELECT d.nama_driver FROM driver d
		LEFT JOIN users u ON u.id_driver = d.id_driver
		WHERE d.id_driver = $1 AND COALESCE(d.tipe_driver, 'reguler') = $2
		  AND COALESCE(d.status_driver, '') <> 'nonaktif' AND u.id_user IS NULL`, id, tipe).Scan(&nama)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrActorNotAvailable
	}
	return nama, err
}

func (r *Repository) ActivateKaptenAccount(ctx context.Context, idUser int64, username, passwordHash string, updatedBy int64) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		UPDATE users SET username=$1, password=$2, must_set_password=false, updated_at=NOW(), updated_by=$3
		WHERE id_user=$4 AND role='kapten' AND COALESCE(must_set_password, false)=true
		RETURNING id_user`, username, passwordHash, updatedBy, idUser).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrActorNotAvailable
	}
	return id, err
}

// DropPoint — admin CRUD.

type DropPoint struct {
	ID            int64    `json:"id_drop_point"`
	NamaDropPoint string   `json:"nama_drop_point"`
	Alamat        *string  `json:"alamat,omitempty"`
	Latitude      *float64 `json:"latitude,omitempty"`
	Longitude     *float64 `json:"longitude,omitempty"`
	Status        string   `json:"status"`
	CreatedAt     *string  `json:"created_at,omitempty"`
	CreatedBy     *int64   `json:"created_by,omitempty"`
	CreatedByName string   `json:"created_by_name,omitempty"`
	UpdatedAt     *string  `json:"updated_at,omitempty"`
	UpdatedBy     *int64   `json:"updated_by,omitempty"`
	UpdatedByName string   `json:"updated_by_name,omitempty"`
}

type DropPointRequest struct {
	NamaDropPoint string   `json:"nama_drop_point"`
	Alamat        *string  `json:"alamat,omitempty"`
	Latitude      *float64 `json:"latitude,omitempty"`
	Longitude     *float64 `json:"longitude,omitempty"`
	Status        string   `json:"status"`
}

func (r *Repository) ListDropPoint(ctx context.Context) ([]DropPoint, error) {
	rows, err := r.db.Query(ctx, `
		SELECT dp.id_drop_point, dp.nama_drop_point, dp.alamat, dp.latitude, dp.longitude, COALESCE(dp.status, 'aktif'),
		       dp.created_at, dp.created_by, COALESCE(u1.username, ''),
		       dp.updated_at, dp.updated_by, COALESCE(u2.username, '')
		FROM drop_point dp
		LEFT JOIN users u1 ON u1.id_user = dp.created_by
		LEFT JOIN users u2 ON u2.id_user = dp.updated_by
		ORDER BY dp.id_drop_point`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []DropPoint
	for rows.Next() {
		var dp DropPoint
		if err := rows.Scan(&dp.ID, &dp.NamaDropPoint, &dp.Alamat, &dp.Latitude, &dp.Longitude, &dp.Status,
			&dp.CreatedAt, &dp.CreatedBy, &dp.CreatedByName, &dp.UpdatedAt, &dp.UpdatedBy, &dp.UpdatedByName); err != nil {
			return nil, fmt.Errorf("scan drop_point: %w", err)
		}
		items = append(items, dp)
	}
	return items, rows.Err()
}

func (r *Repository) CreateDropPoint(ctx context.Context, req DropPointRequest, createdBy int64) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO drop_point (nama_drop_point, alamat, latitude, longitude, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id_drop_point`,
		req.NamaDropPoint, req.Alamat, req.Latitude, req.Longitude, req.Status, createdBy,
	).Scan(&id)
	return id, err
}

func (r *Repository) UpdateDropPoint(ctx context.Context, id int64, req DropPointRequest, updatedBy int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE drop_point SET nama_drop_point=$1, alamat=$2, latitude=$3, longitude=$4, status=$5,
		                      updated_at=NOW(), updated_by=$6
		WHERE id_drop_point=$7`,
		req.NamaDropPoint, req.Alamat, req.Latitude, req.Longitude, req.Status, updatedBy, id,
	)
	return err
}

func (r *Repository) DeleteDropPoint(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx, `UPDATE drop_point SET status='nonaktif' WHERE id_drop_point=$1`, id)
	return err
}

// ──────── Kapten (profil + akun + mapping seller) ────────

// sellersOfUsers mengambil mapping seller untuk beberapa id_user sekaligus.
func sellersOfUsers(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, userIDs []int64) (map[int64][]KaptenSeller, error) {
	out := map[int64][]KaptenSeller{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT ksm.id_user, s.id_seller, COALESCE(s.kode_seller, ''), s.nama_seller
		FROM kapten_seller_map ksm
		JOIN seller s ON s.id_seller = ksm.id_seller
		WHERE ksm.id_user = ANY($1)
		ORDER BY s.nama_seller`, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var s KaptenSeller
		if err := rows.Scan(&uid, &s.IDSeller, &s.KodeSeller, &s.NamaSeller); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], s)
	}
	return out, rows.Err()
}

// implantsOfUsers mengambil mapping implant (+peran) untuk beberapa id_user sekaligus.
func implantsOfUsers(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, userIDs []int64) (map[int64][]KaptenImplant, error) {
	out := map[int64][]KaptenImplant{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT kim.id_user, i.id_implant, COALESCE(i.kode_implant, ''), i.nama_implant,
		       COALESCE(kim.peran, 'utama'),
		       COALESCE(kim.id_titik_implant, i.id_implant),
		       COALESCE(ht.nama_implant, i.nama_implant)
		FROM kapten_implant_map kim
		JOIN implant i ON i.id_implant = kim.id_implant
		LEFT JOIN implant ht ON ht.id_implant = COALESCE(kim.id_titik_implant, i.id_implant)
		WHERE kim.id_user = ANY($1)
		ORDER BY COALESCE(ht.nama_implant, i.nama_implant), i.nama_implant`, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var im KaptenImplant
		if err := rows.Scan(&uid, &im.IDImplant, &im.KodeImplant, &im.NamaImplant, &im.Peran,
			&im.IDTitikImplant, &im.NamaTitikImplant); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], im)
	}
	return out, rows.Err()
}

func (r *Repository) ListKapten(ctx context.Context) ([]Kapten, error) {
	rows, err := r.db.Query(ctx, `
		SELECT k.id_kapten, k.id_user, COALESCE(u.username, ''), k.nama, k.no_hp,
		       COALESCE(k.status, 'aktif'),
		       k.created_at, k.created_by, COALESCE(uc.username, ''),
		       k.updated_at, k.updated_by, COALESCE(uu.username, '')
		FROM kapten k
		LEFT JOIN users u ON u.id_user = k.id_user
		LEFT JOIN users uc ON uc.id_user = k.created_by
		LEFT JOIN users uu ON uu.id_user = k.updated_by
		ORDER BY k.id_kapten`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Kapten
	var uids []int64
	for rows.Next() {
		var k Kapten
		if err := rows.Scan(&k.ID, &k.IDUser, &k.Username, &k.Nama, &k.NoHP, &k.Status,
			&k.CreatedAt, &k.CreatedBy, &k.CreatedByName, &k.UpdatedAt, &k.UpdatedBy, &k.UpdatedByName); err != nil {
			return nil, err
		}
		items = append(items, k)
		if k.IDUser != nil {
			uids = append(uids, *k.IDUser)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sellers, err := sellersOfUsers(ctx, r.db, uids)
	if err != nil {
		return nil, err
	}
	implants, err := implantsOfUsers(ctx, r.db, uids)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].IDUser != nil {
			items[i].Sellers = sellers[*items[i].IDUser]
			items[i].Implants = implants[*items[i].IDUser]
		}
	}
	return items, nil
}

func (r *Repository) GetKapten(ctx context.Context, id int64) (*Kapten, error) {
	var k Kapten
	err := r.db.QueryRow(ctx, `
		SELECT k.id_kapten, k.id_user, COALESCE(u.username, ''), k.nama, k.no_hp,
		       COALESCE(k.status, 'aktif'),
		       k.created_at, k.created_by, COALESCE(uc.username, ''),
		       k.updated_at, k.updated_by, COALESCE(uu.username, '')
		FROM kapten k
		LEFT JOIN users u ON u.id_user = k.id_user
		LEFT JOIN users uc ON uc.id_user = k.created_by
		LEFT JOIN users uu ON uu.id_user = k.updated_by
		WHERE k.id_kapten = $1`, id).Scan(
		&k.ID, &k.IDUser, &k.Username, &k.Nama, &k.NoHP, &k.Status,
		&k.CreatedAt, &k.CreatedBy, &k.CreatedByName, &k.UpdatedAt, &k.UpdatedBy, &k.UpdatedByName)
	if err != nil {
		return nil, err
	}
	if k.IDUser != nil {
		sellers, err := sellersOfUsers(ctx, r.db, []int64{*k.IDUser})
		if err != nil {
			return nil, err
		}
		k.Sellers = sellers[*k.IDUser]
		implants, err := implantsOfUsers(ctx, r.db, []int64{*k.IDUser})
		if err != nil {
			return nil, err
		}
		k.Implants = implants[*k.IDUser]
	}
	return &k, nil
}

// validateSellers memastikan semua id ada & seller aktif.
func validateSellers(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var ok int
	err := q.QueryRow(ctx, `SELECT COUNT(*) FROM seller WHERE id_seller = ANY($1) AND status = 'aktif' AND COALESCE(is_dropper, FALSE) = FALSE`, ids).Scan(&ok)
	if err != nil {
		return err
	}
	if ok != len(ids) {
		return fmt.Errorf("sebagian seller tidak ditemukan / tidak aktif")
	}
	return nil
}

// validateImplants memastikan semua id ada & implant aktif.
func validateImplants(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var ok int
	err := q.QueryRow(ctx, `SELECT COUNT(*) FROM implant WHERE id_implant = ANY($1) AND status = 'aktif'`, ids).Scan(&ok)
	if err != nil {
		return err
	}
	if ok != len(ids) {
		return fmt.Errorf("sebagian implant tidak ditemukan / tidak aktif")
	}
	return nil
}

// peranImplant menormalkan peran (default 'utama', aturan longgar).
func peranImplant(peran map[int64]string, id int64) (string, error) {
	p := "utama"
	if peran != nil {
		if v, ok := peran[id]; ok && v != "" {
			p = v
		}
	}
	if p != "utama" && p != "cadangan" {
		return "", fmt.Errorf("peran implant harus 'utama' atau 'cadangan'")
	}
	return p, nil
}

// normalisasiImplantTitik memastikan setiap implant punya host yang valid.
// kanonik berisi titik milik kapten aktif lain untuk implant yang sama; host
// dari kanonik boleh berada di luar pilihan karena kapten backup mengikuti
// titik penjemputan yang sudah ada. Host lain wajib termasuk pilihan dan
// menunjuk dirinya sendiri (tidak ada rantai/cycle).
func normalisasiImplantTitik(implantIDs []int64, titik, kanonik map[int64]int64) (map[int64]int64, error) {
	selected := make(map[int64]bool, len(implantIDs))
	for _, id := range implantIDs {
		selected[id] = true
	}
	out := make(map[int64]int64, len(implantIDs))
	for _, id := range implantIDs {
		host := id
		if v, ok := titik[id]; ok && v > 0 {
			host = v
		}
		if v, ok := kanonik[id]; ok && v > 0 {
			host = v
		}
		if !selected[host] {
			if _, ok := kanonik[id]; !ok {
				return nil, fmt.Errorf("titik implant %d harus salah satu implant yang dipilih", id)
			}
		}
		out[id] = host
	}
	for _, host := range out {
		if selected[host] && out[host] != host {
			return nil, fmt.Errorf("implant titik harus menunjuk dirinya sendiri")
		}
	}
	return out, nil
}

// titikKanonikImplant mengambil titik penjemputan yang sudah dipakai kapten
// aktif lain untuk implant yang sama. Kapten tambahan (backup) mengikuti titik
// tersebut agar rute & marker peta tetap konsisten. excludeUserID dipakai saat
// update agar mapping sendiri tidak dihitung.
func titikKanonikImplant(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, implantIDs []int64, excludeUserID int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(implantIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (kim.id_implant)
		       kim.id_implant, COALESCE(kim.id_titik_implant, i.id_implant)
		FROM kapten_implant_map kim
		JOIN kapten k ON k.id_user = kim.id_user
		JOIN implant i ON i.id_implant = kim.id_implant
		WHERE kim.id_implant = ANY($1)
		  AND kim.id_user <> $2
		  AND COALESCE(k.status, 'aktif') = 'aktif'
		ORDER BY kim.id_implant,
		         CASE WHEN kim.peran = 'utama' THEN 0 ELSE 1 END,
		         kim.id_user`, implantIDs, excludeUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var idImplant, idTitik int64
		if err := rows.Scan(&idImplant, &idTitik); err != nil {
			return nil, err
		}
		if idTitik > 0 {
			out[idImplant] = idTitik
		}
	}
	return out, rows.Err()
}

// CreateKaptenTx membuat akun users (role kapten) + profil kapten + mapping seller & implant.
func (r *Repository) CreateKaptenTx(ctx context.Context, username, passwordHash, nama string, noHP *string, status string, sellerIDs, implantIDs []int64, implantPeran map[int64]string, implantTitik map[int64]int64, createdBy int64) (idKapten, idUser int64, err error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)

	if err := validateSellers(ctx, tx, sellerIDs); err != nil {
		return 0, 0, err
	}
	if err := validateImplants(ctx, tx, implantIDs); err != nil {
		return 0, 0, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO users (username, password, role, status, must_set_password, created_by)
		VALUES ($1, $2, 'kapten', $3, true, $4) RETURNING id_user`,
		username, passwordHash, status, createdBy,
	).Scan(&idUser)
	if err != nil {
		return 0, 0, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO kapten (id_user, nama, no_hp, status, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING id_kapten`,
		idUser, nama, noHP, status, createdBy,
	).Scan(&idKapten)
	if err != nil {
		return 0, 0, err
	}
	for _, sid := range sellerIDs {
		if _, err := tx.Exec(ctx, `INSERT INTO kapten_seller_map (id_user, id_seller) VALUES ($1, $2)`, idUser, sid); err != nil {
			return 0, 0, err
		}
	}
	if status == "aktif" && len(implantIDs) > 0 {
		kanonik, err := titikKanonikImplant(ctx, tx, implantIDs, idUser)
		if err != nil {
			return 0, 0, err
		}
		titik, err := normalisasiImplantTitik(implantIDs, implantTitik, kanonik)
		if err != nil {
			return 0, 0, err
		}
		for _, iid := range implantIDs {
			p, err := peranImplant(implantPeran, iid)
			if err != nil {
				return 0, 0, err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO kapten_implant_map (id_user, id_implant, peran, id_titik_implant)
				VALUES ($1, $2, $3, $4)`, idUser, iid, p, titik[iid]); err != nil {
				return 0, 0, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return idKapten, idUser, nil
}

// UpdateKaptenTx ubah profil; sellerIDs==nil berarti mapping seller tidak diubah,
// implantIDs==nil berarti mapping implant tidak diubah.
// Status selalu disinkronkan ke akun users.
func (r *Repository) UpdateKaptenTx(ctx context.Context, id int64, nama string, noHP *string, status string, sellerIDs, implantIDs []int64, gantiSeller, gantiImplant bool, implantPeran map[int64]string, implantTitik map[int64]int64, updatedBy int64) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var idUser *int64
	err = tx.QueryRow(ctx, `
		UPDATE kapten SET nama=$1, no_hp=$2, status=$3, updated_at=NOW(), updated_by=$4
		WHERE id_kapten=$5 RETURNING id_user`,
		nama, noHP, status, updatedBy, id,
	).Scan(&idUser)
	if err != nil {
		return err
	}
	if idUser != nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET status=$1, updated_at=NOW(), updated_by=$2 WHERE id_user=$3`, status, updatedBy, *idUser); err != nil {
			return err
		}
	}
	if gantiSeller {
		if err := validateSellers(ctx, tx, sellerIDs); err != nil {
			return err
		}
		if idUser != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM kapten_seller_map WHERE id_user=$1`, *idUser); err != nil {
				return err
			}
			for _, sid := range sellerIDs {
				if _, err := tx.Exec(ctx, `INSERT INTO kapten_seller_map (id_user, id_seller) VALUES ($1, $2)`, *idUser, sid); err != nil {
					return err
				}
			}
		}
	}
	if idUser != nil {
		if status != "aktif" {
			// Nonaktif melepas seluruh mapping implant agar bisa dipakai kapten lain.
			if _, err := tx.Exec(ctx, `DELETE FROM kapten_implant_map WHERE id_user=$1`, *idUser); err != nil {
				return err
			}
		} else if gantiImplant {
			if err := validateImplants(ctx, tx, implantIDs); err != nil {
				return err
			}
			kanonik, err := titikKanonikImplant(ctx, tx, implantIDs, *idUser)
			if err != nil {
				return err
			}
			titik, err := normalisasiImplantTitik(implantIDs, implantTitik, kanonik)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM kapten_implant_map WHERE id_user=$1`, *idUser); err != nil {
				return err
			}
			for _, iid := range implantIDs {
				p, err := peranImplant(implantPeran, iid)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO kapten_implant_map (id_user, id_implant, peran, id_titik_implant)
					VALUES ($1, $2, $3, $4)`, *idUser, iid, p, titik[iid]); err != nil {
					return err
				}
			}
		} else {
			var count int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM kapten_implant_map WHERE id_user=$1`, *idUser).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				return fmt.Errorf("kapten aktif wajib memegang minimal 1 implant")
			}
		}
	}
	return tx.Commit(ctx)
}

// DeleteKaptenTx hapus lunak: mapping + profil dihapus, akun dinonaktifkan (riwayat aman).
func (r *Repository) DeleteKaptenTx(ctx context.Context, id int64, updatedBy int64) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var idUser *int64
	err = tx.QueryRow(ctx, `DELETE FROM kapten WHERE id_kapten=$1 RETURNING id_user`, id).Scan(&idUser)
	if err != nil {
		return err
	}
	if idUser != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM kapten_seller_map WHERE id_user=$1`, *idUser); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM kapten_implant_map WHERE id_user=$1`, *idUser); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET status='nonaktif', updated_at=NOW(), updated_by=$1 WHERE id_user=$2`, updatedBy, *idUser); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
