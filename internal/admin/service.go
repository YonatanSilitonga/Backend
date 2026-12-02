package admin

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// ValidRoles adalah daftar role yang diakui sistem.
var ValidRoles = map[string]bool{
	"admin":         true,
	"developer":     true,
	"direktur":      true,
	"tower_control": true,
	"koor_gudang":   true,
	"driver":        true,
	"driver_pickup": true,
	"kapten":        true,
}

func checkRole(role string) error {
	if !ValidRoles[role] {
		return fmt.Errorf("role tidak dikenal: %s", role)
	}
	return nil
}

// ──────── Driver ────────
func (s *Service) ListDriver(ctx context.Context) ([]Driver, error) { return s.repo.ListDriver(ctx) }

var rePhone62 = regexp.MustCompile(`^628\d{8,11}$`)

func validateAndNormalizePhone(phone *string, label string) (*string, error) {
	if phone == nil {
		return nil, nil
	}
	cleaned := strings.TrimSpace(*phone)
	if cleaned == "" {
		return nil, nil
	}
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	cleaned = strings.TrimPrefix(cleaned, "+")

	if strings.HasPrefix(cleaned, "0") {
		cleaned = "62" + cleaned[1:]
	}
	if !rePhone62.MatchString(cleaned) {
		return nil, fmt.Errorf("nomor HP %s harus berformat '628...' (11-14 digit)", label)
	}
	return &cleaned, nil
}

func (s *Service) CreateDriver(ctx context.Context, r DriverRequest, createdBy int64) (int64, error) {
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "driver")
	if err != nil {
		return 0, err
	}
	r.NoHP = cleanPhone
	return s.repo.CreateDriver(ctx, r, createdBy)
}
func (s *Service) UpdateDriver(ctx context.Context, id int64, r DriverRequest, updatedBy int64) error {
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "driver")
	if err != nil {
		return err
	}
	r.NoHP = cleanPhone
	return s.repo.UpdateDriver(ctx, id, r, updatedBy)
}
func (s *Service) DeleteDriver(ctx context.Context, id int64) error {
	return s.repo.DeleteDriver(ctx, id)
}

// ──────── Kendaraan ────────
func (s *Service) ListKendaraan(ctx context.Context) ([]Kendaraan, error) {
	return s.repo.ListKendaraan(ctx)
}
func (s *Service) CreateKendaraan(ctx context.Context, r KendaraanRequest, createdBy int64) (int64, error) {
	return s.repo.CreateKendaraan(ctx, r, createdBy)
}
func (s *Service) UpdateKendaraan(ctx context.Context, id int64, r KendaraanRequest, updatedBy int64) error {
	return s.repo.UpdateKendaraan(ctx, id, r, updatedBy)
}
func (s *Service) DeleteKendaraan(ctx context.Context, id int64) error {
	return s.repo.DeleteKendaraan(ctx, id)
}

// ──────── Seller ────────
func clearDropperAddressFields(r *SellerRequest) {
	if !r.IsDropper {
		return
	}
	r.Alamat = nil
	r.Kota = nil
	r.Area = nil
	r.Latitude = nil
	r.Longitude = nil
}

func (s *Service) ListSeller(ctx context.Context) ([]Seller, error) { return s.repo.ListSeller(ctx) }
func (s *Service) CreateSeller(ctx context.Context, r SellerRequest, createdBy int64) (int64, error) {
	cleanKode := strings.TrimSpace(r.KodeSeller)
	if cleanKode == "" {
		return 0, fmt.Errorf("kode seller wajib diisi secara manual")
	}
	exists, err := s.repo.CheckKodeSellerExists(ctx, cleanKode, 0)
	if err == nil && exists {
		return 0, fmt.Errorf("kode seller '%s' sudah terdaftar, gunakan kode lain", cleanKode)
	}
	clean, err := validateAndNormalizePhone(r.NoHP, "seller")
	if err != nil {
		return 0, err
	}
	r.NoHP = clean
	clearDropperAddressFields(&r)
	return s.repo.CreateSeller(ctx, r, createdBy)
}
func (s *Service) UpdateSeller(ctx context.Context, id int64, r SellerRequest, updatedBy int64) error {
	cleanKode := strings.TrimSpace(r.KodeSeller)
	if cleanKode != "" {
		exists, err := s.repo.CheckKodeSellerExists(ctx, cleanKode, id)
		if err == nil && exists {
			return fmt.Errorf("kode seller '%s' sudah terdaftar, gunakan kode lain", cleanKode)
		}
		r.KodeSeller = strings.ToUpper(cleanKode)
	}
	clean, err := validateAndNormalizePhone(r.NoHP, "seller")
	if err != nil {
		return err
	}
	r.NoHP = clean
	clearDropperAddressFields(&r)
	return s.repo.UpdateSeller(ctx, id, r, updatedBy)
}
func (s *Service) DeleteSeller(ctx context.Context, id int64) error {
	return s.repo.DeleteSeller(ctx, id)
}

// ──────── Implant (master lokasi implant, terpisah dari seller) ────────
func (s *Service) ListImplant(ctx context.Context) ([]Implant, error) { return s.repo.ListImplant(ctx) }
func (s *Service) CreateImplant(ctx context.Context, r ImplantRequest, createdBy int64) (int64, error) {
	clean, err := validateAndNormalizePhone(r.NoHP, "implant")
	if err != nil {
		return 0, err
	}
	r.NoHP = clean
	return s.repo.CreateImplant(ctx, r)
}
func (s *Service) UpdateImplant(ctx context.Context, id int64, r ImplantRequest, updatedBy int64) error {
	clean, err := validateAndNormalizePhone(r.NoHP, "implant")
	if err != nil {
		return err
	}
	r.NoHP = clean
	return s.repo.UpdateImplant(ctx, id, r)
}
func (s *Service) DeleteImplant(ctx context.Context, id int64) error {
	return s.repo.DeleteImplant(ctx, id)
}

// ──────── Gudang ────────
func (s *Service) ListGudang(ctx context.Context) ([]Gudang, error) { return s.repo.ListGudang(ctx) }
func (s *Service) CreateGudang(ctx context.Context, r GudangRequest, createdBy int64) (int64, error) {
	return s.repo.CreateGudang(ctx, r, createdBy)
}
func (s *Service) UpdateGudang(ctx context.Context, id int64, r GudangRequest, updatedBy int64) error {
	return s.repo.UpdateGudang(ctx, id, r, updatedBy)
}
func (s *Service) DeleteGudang(ctx context.Context, id int64) error {
	return s.repo.DeleteGudang(ctx, id)
}

// ──────── DropPoint ────────
func (s *Service) ListDropPoint(ctx context.Context) ([]DropPoint, error) {
	return s.repo.ListDropPoint(ctx)
}
func (s *Service) CreateDropPoint(ctx context.Context, r DropPointRequest, createdBy int64) (int64, error) {
	return s.repo.CreateDropPoint(ctx, r, createdBy)
}
func (s *Service) UpdateDropPoint(ctx context.Context, id int64, r DropPointRequest, updatedBy int64) error {
	return s.repo.UpdateDropPoint(ctx, id, r, updatedBy)
}
func (s *Service) DeleteDropPoint(ctx context.Context, id int64) error {
	return s.repo.DeleteDropPoint(ctx, id)
}

// ──────── User ────────
func (s *Service) ListUser(ctx context.Context) ([]User, error) { return s.repo.ListUser(ctx) }

func (s *Service) CreateUser(ctx context.Context, r UserRequest, createdBy int64) (int64, error) {
	if err := checkRole(r.Role); err != nil {
		return 0, err
	}
	r.Username = strings.TrimSpace(r.Username)
	if r.Username == "" {
		return 0, fmt.Errorf("username wajib diisi")
	}
	if len(r.Password) < 6 {
		return 0, fmt.Errorf("password minimal 6 karakter")
	}
	exists, err := s.repo.UserExists(ctx, r.Username)
	if err != nil {
		return 0, err
	}
	if exists {
		return 0, ErrUsernameExists
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(r.Password), bcrypt.DefaultCost)
	if err != nil {
		return 0, err
	}

	switch r.Role {
	case "kapten":
		if r.KaptenUserID == nil {
			return 0, fmt.Errorf("pilih nama kapten")
		}
		return s.repo.ActivateKaptenAccount(ctx, *r.KaptenUserID, r.Username, string(hash), createdBy)
	case "koor_gudang":
		if r.IDKoorGudang == nil {
			return 0, fmt.Errorf("pilih nama koordinator gudang")
		}
		nama, err := s.repo.LinkableKoordinatorGudang(ctx, *r.IDKoorGudang)
		if err != nil {
			return 0, err
		}
		r.Name = nama
		r.IDDriver, r.KaryawanID = nil, nil
	case "driver", "driver_pickup":
		if r.IDDriver == nil {
			return 0, fmt.Errorf("pilih nama driver")
		}
		tipe := "reguler"
		if r.Role == "driver_pickup" {
			tipe = "pickup"
		}
		nama, err := s.repo.LinkableDriver(ctx, *r.IDDriver, tipe)
		if err != nil {
			return 0, err
		}
		r.Name = nama
		r.KaryawanID, r.IDKoorGudang = nil, nil
	default:
		if r.KaryawanID == nil {
			return 0, fmt.Errorf("pilih nama karyawan")
		}
		nama, err := s.repo.LinkableKaryawan(ctx, r.Role, *r.KaryawanID)
		if err != nil {
			return 0, err
		}
		r.Name = nama
		r.IDDriver, r.IDKoorGudang = nil, nil
	}
	return s.repo.CreateUser(ctx, r, string(hash), createdBy)
}

func (s *Service) UpdateUserRole(ctx context.Context, id int64, role string, updatedBy int64) error {
	if err := checkRole(role); err != nil {
		return err
	}
	return s.repo.UpdateUserRole(ctx, id, role, updatedBy)
}

func (s *Service) UpdateUserStatus(ctx context.Context, id int64, status string, updatedBy int64) error {
	return s.repo.UpdateUserStatus(ctx, id, status, updatedBy)
}

func (s *Service) ResetPassword(ctx context.Context, id int64, newPassword string, updatedBy int64) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.repo.ResetPassword(ctx, id, string(hash), updatedBy)
}

// ──────── Karyawan (master pegawai kantor) ────────

var peranKantor = map[string]bool{
	"admin":         true,
	"developer":     true,
	"direktur":      true,
	"tower_control": true,
}

func (s *Service) ListKaryawan(ctx context.Context, peran string) ([]Karyawan, error) {
	return s.repo.ListKaryawan(ctx, peran)
}

func validStatus(v string) string {
	if v == "nonaktif" {
		return "nonaktif"
	}
	return "aktif"
}

// generateNIK membuat NIK 16 digit unik untuk Direktur yang tidak membutuhkan NIK.
func generateNIK() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	n := binary.BigEndian.Uint64(b[:]) % 10000000000000000
	return fmt.Sprintf("%016d", n), nil
}

func (s *Service) CreateKaryawan(ctx context.Context, r KaryawanRequest, createdBy int64) (int64, error) {
	r.Nama = strings.TrimSpace(r.Nama)
	if r.Nama == "" {
		return 0, fmt.Errorf("nama wajib diisi")
	}
	if r.Peran == "" || !peranKantor[r.Peran] {
		return 0, fmt.Errorf("peran tidak valid")
	}
	if r.NIK == nil || strings.TrimSpace(*r.NIK) == "" {
		if r.Peran != "direktur" {
			return 0, fmt.Errorf("NIK wajib diisi")
		}
		nik, err := generateNIK()
		if err != nil {
			return 0, fmt.Errorf("gagal membuat NIK direktur")
		}
		r.NIK = &nik
	}
	r.Status = validStatus(r.Status)
	return s.repo.CreateKaryawan(ctx, r, createdBy)
}

func (s *Service) UpdateKaryawan(ctx context.Context, id int64, r KaryawanRequest, updatedBy int64) error {
	r.Nama = strings.TrimSpace(r.Nama)
	if r.Nama == "" {
		return fmt.Errorf("nama wajib diisi")
	}
	r.Status = validStatus(r.Status)
	return s.repo.UpdateKaryawan(ctx, id, r, updatedBy)
}

func (s *Service) DeleteKaryawan(ctx context.Context, id int64) error {
	return s.repo.DeleteKaryawan(ctx, id)
}

// ──────── Koordinator Gudang ────────

func (s *Service) ListKoordinatorGudang(ctx context.Context) ([]KoordinatorGudang, error) {
	return s.repo.ListKoordinatorGudang(ctx)
}

func (s *Service) CreateKoordinatorGudang(ctx context.Context, r KoordinatorGudangRequest, createdBy int64) (int64, error) {
	r.Nama = strings.TrimSpace(r.Nama)
	if r.Nama == "" {
		return 0, fmt.Errorf("nama wajib diisi")
	}
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "koordinator gudang")
	if err != nil {
		return 0, err
	}
	r.NoHP = cleanPhone
	r.Status = validStatus(r.Status)
	return s.repo.CreateKoordinatorGudang(ctx, r, createdBy)
}

func (s *Service) UpdateKoordinatorGudang(ctx context.Context, id int64, r KoordinatorGudangRequest, updatedBy int64) error {
	r.Nama = strings.TrimSpace(r.Nama)
	if r.Nama == "" {
		return fmt.Errorf("nama wajib diisi")
	}
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "koordinator gudang")
	if err != nil {
		return err
	}
	r.NoHP = cleanPhone
	r.Status = validStatus(r.Status)
	return s.repo.UpdateKoordinatorGudang(ctx, id, r, updatedBy)
}

func (s *Service) DeleteKoordinatorGudang(ctx context.Context, id int64, updatedBy int64) error {
	return s.repo.DeleteKoordinatorGudang(ctx, id, updatedBy)
}

func (s *Service) ListLinkableActors(ctx context.Context, role string) ([]LinkableActor, error) {
	if err := checkRole(role); err != nil {
		return nil, err
	}
	return s.repo.ListLinkableActors(ctx, role)
}

// ──────── Kapten (profil + akun + mapping seller) ────────

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Service) placeholderKaptenUsername(ctx context.Context) (string, error) {
	for i := 0; i < 5; i++ {
		tok, err := randomToken(6)
		if err != nil {
			return "", err
		}
		candidate := "pending-kpt-" + tok
		exists, err := s.repo.UserExists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("gagal membuat username sementara")
}

func (s *Service) ListKapten(ctx context.Context) ([]Kapten, error) {
	return s.repo.ListKapten(ctx)
}

func (s *Service) GetKapten(ctx context.Context, id int64) (*Kapten, error) {
	return s.repo.GetKapten(ctx, id)
}

// CreateKapten membuat profil + baris login nonaktif (akun diaktifkan di Users & Role).
func (s *Service) CreateKapten(ctx context.Context, r KaptenRequest, createdBy int64) (*KaptenCreated, error) {
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "kapten")
	if err != nil {
		return nil, err
	}
	r.NoHP = cleanPhone
	if strings.TrimSpace(r.Nama) == "" {
		return nil, fmt.Errorf("nama kapten wajib diisi")
	}
	status := r.Status
	if status == "" {
		status = "aktif"
	}
	if status != "aktif" && status != "nonaktif" {
		return nil, fmt.Errorf("status harus 'aktif' atau 'nonaktif'")
	}
	username, err := s.placeholderKaptenUsername(ctx)
	if err != nil {
		return nil, err
	}
	password, err := randomToken(16)
	if err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	// Kapten aktif wajib memegang minimal 1 implant. Kapten nonaktif tidak
	// menyimpan mapping agar implant bisa dipakai kapten lain.
	if status == "aktif" && len(r.ImplantIDs) == 0 {
		return nil, fmt.Errorf("kapten aktif wajib memegang minimal 1 implant")
	}
	idKapten, idUser, err := s.repo.CreateKaptenTx(ctx, username, string(hash), strings.TrimSpace(r.Nama), r.NoHP, status, r.SellerIDs, r.ImplantIDs, r.ImplantPeran, r.ImplantTitik, createdBy)
	if err != nil {
		return nil, err
	}
	return &KaptenCreated{
		IDKapten:     idKapten,
		IDUser:       idUser,
		Username:     "",
		PasswordAwal: "",
		SellerCount:  len(r.SellerIDs),
		ImplantCount: len(r.ImplantIDs),
	}, nil
}

// UpdateKapten ubah profil; sellerIDs==nil berarti mapping seller tidak diubah,
// implantIDs==nil berarti mapping implant tidak diubah.
// Bila implant_ids dikirim, minimal 1 (implant wajib punya kapten & kapten wajib pegang implant).
func (s *Service) UpdateKapten(ctx context.Context, id int64, r KaptenRequest, updatedBy int64) error {
	cleanPhone, err := validateAndNormalizePhone(r.NoHP, "kapten")
	if err != nil {
		return err
	}
	r.NoHP = cleanPhone
	if strings.TrimSpace(r.Nama) == "" {
		return fmt.Errorf("nama kapten wajib diisi")
	}
	status := r.Status
	if status == "" {
		status = "aktif"
	}
	if status != "aktif" && status != "nonaktif" {
		return fmt.Errorf("status harus 'aktif' atau 'nonaktif'")
	}
	if status == "aktif" && r.ImplantIDs != nil && len(r.ImplantIDs) == 0 {
		return fmt.Errorf("kapten aktif wajib memegang minimal 1 implant")
	}
	return s.repo.UpdateKaptenTx(ctx, id, strings.TrimSpace(r.Nama), r.NoHP, status, r.SellerIDs, r.ImplantIDs, r.SellerIDs != nil, r.ImplantIDs != nil, r.ImplantPeran, r.ImplantTitik, updatedBy)
}

func (s *Service) DeleteKapten(ctx context.Context, id int64, updatedBy int64) error {
	return s.repo.DeleteKaptenTx(ctx, id, updatedBy)
}

func (s *Service) DeleteUser(ctx context.Context, id int64) error {
	return s.repo.DeleteUser(ctx, id)
}
