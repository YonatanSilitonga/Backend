package armada

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"backend/internal/eventbus"
	appMiddleware "backend/internal/pkg/middleware"
	"backend/internal/pkg/response"
)

// Handler menyediakan endpoint HTTP untuk modul armada.
type Handler struct {
	svc *Service
	bus *eventbus.Bus
}

func NewHandler(svc *Service, bus *eventbus.Bus) *Handler {
	return &Handler{svc: svc, bus: bus}
}

/* ---------- Master data ---------- */

// ListKendaraan menangani GET /armada/kendaraan.
func (h *Handler) ListKendaraan(c echo.Context) error {
	data, err := h.svc.ListKendaraan(c.Request().Context())
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data kendaraan")
	}
	return response.OK(c, data)
}

// ListDriver menangani GET /armada/driver.
func (h *Handler) ListDriver(c echo.Context) error {
	data, err := h.svc.ListDriver(c.Request().Context())
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data driver")
	}
	return response.OK(c, data)
}

/* ---------- Ritase / Penugasan ---------- */

// ListRitase menangani GET /armada/ritase?driver_id=&tanggal=
// Driver (role=driver) hanya melihat ritase miliknya sendiri (scoping dari JWT).
func (h *Handler) ListRitase(c echo.Context) error {
	driverID, _ := strconv.ParseInt(c.QueryParam("driver_id"), 10, 64)
	startDate := c.QueryParam("start_date")
	endDate := c.QueryParam("end_date")
	tanggal := c.QueryParam("tanggal")
	if tanggal != "" && startDate == "" {
		startDate = tanggal // fallback for old frontend calls
	}

	if role, ok := c.Get(appMiddleware.CtxRole).(string); ok && role == "driver" {
		if did, ok := c.Get(appMiddleware.CtxDriverID).(int64); ok && did > 0 {
			driverID = did
		}
	}

	data, err := h.svc.ListRitase(c.Request().Context(), driverID, startDate, endDate)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data ritase")
	}
	return response.OK(c, data)
}

// GetRitase menangani GET /armada/ritase/:id (detail + timeline).
func (h *Handler) GetRitase(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, "id ritase tidak valid")
	}

	data, err := h.svc.GetRitase(c.Request().Context(), id)
	if err != nil {
		return response.Error(c, http.StatusNotFound, "ritase tidak ditemukan")
	}
	return response.OK(c, data)
}

// CreateRitase menangani POST /armada/ritase (penugasan oleh tower_control).
func (h *Handler) CreateRitase(c echo.Context) error {
	var req CreateRitaseRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}
	if req.KodeRitase == "" || req.IDDriver == 0 || req.IDKendaraan == 0 {
		return response.Error(c, http.StatusBadRequest, "kode_ritase, id_driver, id_kendaraan wajib diisi")
	}

	createdBy, _ := c.Get(appMiddleware.CtxUserID).(int64)
	data, err := h.svc.CreateRitase(c.Request().Context(), req, createdBy)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal membuat ritase")
	}
	return response.Created(c, data)
}

// UpdateStatus menangani POST /armada/ritase/:id/status (tombol 10 status driver).
func (h *Handler) UpdateStatus(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, "id ritase tidak valid")
	}

	var req UpdateStatusRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}
	if req.Status == "" {
		return response.Error(c, http.StatusBadRequest, "status wajib diisi")
	}

	switch req.Status {
	case "mulai_loading", "muat", "muat_barang":
		req.Status = "Muat Barang"
	case "mulai_unloading", "bongkar", "bongkar_barang":
		req.Status = "Bongkar Barang"
	case "bongkar muat barang":
		req.Status = "Muat Barang"
	case "berangkat_gudang":
		req.Status = "Keluar Gudang"
	case "menuju_seller":
		req.Status = "Sedang Menuju"
	case "kembali_ke_gudang", "kembali_gudang", "kembali ke gudang":
		req.Status = "Kembali ke Gudang"
	case "sampai_gudang", "tiba":
		req.Status = "tiba"
	case "selesai":
		req.Status = "Selesai"
	default:
		if strings.HasPrefix(req.Status, "Sedang Menuju") || strings.HasPrefix(req.Status, "Menuju ") {
			req.Status = "Sedang Menuju"
		} else if strings.EqualFold(req.Status, "kembali ke gudang") || strings.HasPrefix(req.Status, "Kembali") {
			req.Status = "Kembali ke Gudang"
		} else if strings.HasPrefix(req.Status, "Tiba di ") || req.Status == "tiba" {
			req.Status = "tiba"
		}
	}

	data, err := h.svc.UpdateStatus(c.Request().Context(), id, req)
	if err != nil {
		return response.Error(c, http.StatusNotFound, "ritase tidak ditemukan")
	}
	h.bus.Publish("force_refresh", "ritase_status_update")
	return response.Created(c, data)
}

// UpdateMuatan menangani PATCH /armada/ritase/:id/muatan (input AWB/Koli/tertinggal).
func (h *Handler) UpdateMuatan(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, "id ritase tidak valid")
	}

	var req UpdateMuatanRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}

	data, err := h.svc.UpdateMuatan(c.Request().Context(), id, req)
	if err != nil {
		return response.Error(c, http.StatusNotFound, "ritase tidak ditemukan")
	}
	h.bus.Publish("force_refresh", "ritase_muatan_update")
	return response.OK(c, data)
}

/* ---------- Tracking ---------- */

// ListTracking menangani GET /armada/tracking.
func (h *Handler) ListTracking(c echo.Context) error {
	data, err := h.svc.ListTracking(c.Request().Context(), 50)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data tracking")
	}
	return response.OK(c, data)
}

// CreateTracking menangani POST /armada/tracking (kirim posisi GPS dari driver).
func (h *Handler) CreateTracking(c echo.Context) error {
	var req CreateTrackingRequest
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format request tidak valid")
	}
	if req.IDRitase == 0 || req.IDKendaraan == 0 || req.IDDriver == 0 {
		return response.Error(c, http.StatusBadRequest, "id_ritase, id_kendaraan, id_driver wajib diisi")
	}

	data, err := h.svc.CreateTracking(c.Request().Context(), req)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan posisi")
	}
	h.bus.Publish("force_refresh", "tracking_update")
	return response.Created(c, data)
}

// GetTrackingMap menangani GET /armada/tracking/map (posisi live + lokasi seller).
func (h *Handler) GetTrackingMap(c echo.Context) error {
	data, err := h.svc.GetTrackingMap(c.Request().Context())
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data peta tracking")
	}
	return response.OK(c, data)
}

// GetTrackingHistory menangani GET /armada/tracking/history?kendaraan_id=&driver_id=&tanggal=
func (h *Handler) GetTrackingHistory(c echo.Context) error {
	idKendaraan, _ := strconv.ParseInt(c.QueryParam("kendaraan_id"), 10, 64)
	idDriver, _ := strconv.ParseInt(c.QueryParam("driver_id"), 10, 64)
	if idKendaraan <= 0 && idDriver <= 0 {
		return response.Error(c, http.StatusBadRequest, "kendaraan_id atau driver_id wajib diisi")
	}
	tanggal := c.QueryParam("tanggal")

	data, err := h.svc.GetTrackingHistory(c.Request().Context(), idKendaraan, idDriver, tanggal)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat tracking")
	}
	return response.OK(c, data)
}

// GetMuatanDetail menangani GET /armada/tracking/muatan-detail?id_ritase=&nama_lokasi=
// — rincian muatan satu titik (input, terkonfirmasi, sisa + daftar konfirmasi).
func (h *Handler) GetMuatanDetail(c echo.Context) error {
	idRitase, _ := strconv.ParseInt(c.QueryParam("id_ritase"), 10, 64)
	namaLokasi := c.QueryParam("nama_lokasi")
	if idRitase <= 0 || namaLokasi == "" {
		return response.Error(c, http.StatusBadRequest, "id_ritase dan nama_lokasi wajib diisi")
	}
	data, err := h.svc.GetMuatanDetail(c.Request().Context(), idRitase, namaLokasi)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil rincian muatan")
	}
	return response.OK(c, data)
}

// GetGpsHistory menangani GET /armada/ritase/:id/gps-history — titik GPS history per ritase.
func (h *Handler) GetGpsHistory(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return response.Error(c, http.StatusBadRequest, "id ritase tidak valid")
	}
	data, err := h.svc.GetGpsHistory(c.Request().Context(), id)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil GPS history")
	}
	return response.OK(c, data)
}

// SaveImplanBarang menangani POST /armada/implan/barang (legacy, id_seller)
// dan POST /armada/implant/barang (baru, id_implant).
func (h *Handler) SaveImplanBarang(c echo.Context) error {
	var req ImplanBarangInput
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format data tidak valid")
	}
	if req.IDSeller <= 0 && req.IDImplant <= 0 {
		return response.Error(c, http.StatusBadRequest, "id_seller atau id_implant wajib diisi")
	}
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "user"
	}
	if err := h.svc.SaveImplanBarang(c.Request().Context(), req, username); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan status barang implan")
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "implan_barang_update")
	}
	return response.OK(c, map[string]string{"message": "status barang implan berhasil disimpan"})
}

// GetImplanBarangHistory menangani GET /armada/implan/:id/history (legacy id_seller)
func (h *Handler) GetImplanBarangHistory(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return response.Error(c, http.StatusBadRequest, "id seller tidak valid")
	}
	logs, err := h.svc.GetImplanBarangHistory(c.Request().Context(), id)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat barang implan")
	}
	return response.OK(c, logs)
}

// GetImplantBarangHistory menangani GET /armada/implant/:id/history (baru id_implant)
func (h *Handler) GetImplantBarangHistory(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return response.Error(c, http.StatusBadRequest, "id implant tidak valid")
	}
	logs, err := h.svc.GetImplantBarangHistory(c.Request().Context(), id)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat barang implant")
	}
	return response.OK(c, logs)
}

// ListDriverPickups menangani GET /armada/pickup/drivers
func (h *Handler) ListDriverPickups(c echo.Context) error {
	data, err := h.svc.ListDriverPickups(c.Request().Context())
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil data driver pickup")
	}
	return response.OK(c, data)
}

// SaveDriverPickupBarang menangani POST /armada/pickup/barang
func (h *Handler) SaveDriverPickupBarang(c echo.Context) error {
	var req DriverPickupInput
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format data tidak valid")
	}
	if req.IDUser <= 0 && req.NamaDriver == "" {
		return response.Error(c, http.StatusBadRequest, "id_user atau nama_driver wajib diisi")
	}
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "user"
	}
	if err := h.svc.SaveDriverPickupBarang(c.Request().Context(), req, username); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan muatan driver pickup")
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "driver_pickup_update")
	}
	return response.OK(c, map[string]string{"message": "muatan driver pickup berhasil disimpan"})
}

// SaveDriverPickupBatch menangani POST /armada/pickup/batch
func (h *Handler) SaveDriverPickupBatch(c echo.Context) error {
	var req DriverPickupBatchInput
	if err := c.Bind(&req); err != nil {
		return response.Error(c, http.StatusBadRequest, "format data tidak valid")
	}
	if req.IDUser <= 0 && req.NamaDriver == "" {
		return response.Error(c, http.StatusBadRequest, "id_user atau nama_driver wajib diisi")
	}
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "user"
	}
	if err := h.svc.SaveDriverPickupBatch(c.Request().Context(), req, username); err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal menyimpan muatan driver pickup")
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "driver_pickup_batch_update")
	}
	return response.OK(c, map[string]string{"message": "seluruh muatan driver pickup berhasil disimpan"})
}

// ListAllDriverPickupHistory menangani GET /armada/pickup/history
func (h *Handler) ListAllDriverPickupHistory(c echo.Context) error {
	var idUser int64
	if idStr := c.QueryParam("id_user"); idStr != "" {
		idUser, _ = strconv.ParseInt(idStr, 10, 64)
	}
	startDate := c.QueryParam("start_date")
	endDate := c.QueryParam("end_date")
	if tanggal := c.QueryParam("tanggal"); tanggal != "" && startDate == "" && endDate == "" {
		startDate = tanggal
		endDate = tanggal
	}
	status := c.QueryParam("status")
	limit, _ := strconv.Atoi(c.QueryParam("limit"))

	logs, err := h.svc.ListAllDriverPickupHistory(c.Request().Context(), idUser, startDate, endDate, status, limit)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat pickup: "+err.Error())
	}
	if logs == nil {
		logs = []DriverPickupLog{}
	}
	return response.OK(c, logs)
}

// GetDriverPickupHistory menangani GET /armada/pickup/:id/history
func (h *Handler) GetDriverPickupHistory(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return response.Error(c, http.StatusBadRequest, "id driver tidak valid")
	}
	tanggal := c.QueryParam("tanggal")
	logs, err := h.svc.GetDriverPickupHistory(c.Request().Context(), id, tanggal)
	if err != nil {
		return response.Error(c, http.StatusInternalServerError, "gagal mengambil riwayat muatan driver pickup")
	}
	return response.OK(c, logs)
}

// ForceFinishDriverPickup menangani POST /armada/pickup/:id/force-finish (khusus developer).
func (h *Handler) ForceFinishDriverPickup(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 0 {
		return response.Error(c, http.StatusBadRequest, "id user tidak valid")
	}
	var req struct {
		NamaDriver string `json:"nama_driver"`
		PlatNomor  string `json:"plat_nomor"`
		Catatan    string `json:"catatan"`
	}
	_ = c.Bind(&req)
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "developer"
	}
	if err := h.svc.ForceFinishDriverPickup(c.Request().Context(), id, req.NamaDriver, req.PlatNomor, req.Catatan, username); err != nil {
		return response.Error(c, http.StatusBadRequest, err.Error())
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "driver_pickup_update")
	}
	return response.OK(c, map[string]string{"message": "perjalanan driver pickup berhasil diselesaikan"})
}

// ForceFinishRitase menangani POST /armada/ritase/:id/force-finish (khusus developer).
func (h *Handler) ForceFinishRitase(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return response.Error(c, http.StatusBadRequest, "id ritase tidak valid")
	}
	var req struct {
		Catatan string `json:"catatan"`
	}
	_ = c.Bind(&req)
	username, _ := c.Get(appMiddleware.CtxUsername).(string)
	if username == "" {
		username = "developer"
	}
	if err := h.svc.ForceFinishRitase(c.Request().Context(), id, req.Catatan, username); err != nil {
		return response.Error(c, http.StatusBadRequest, err.Error())
	}
	if h.bus != nil {
		h.bus.Publish("force_refresh", "ritase_update")
	}
	return response.OK(c, map[string]string{"message": "ritase berhasil diselesaikan"})
}

// RegisterDeveloperRoutes memasang route tindakan khusus role developer.
func (h *Handler) RegisterDeveloperRoutes(g *echo.Group, authMW, devMW echo.MiddlewareFunc) {
	g.POST("/armada/pickup/:id/force-finish", h.ForceFinishDriverPickup, authMW, devMW)
	g.POST("/armada/ritase/:id/force-finish", h.ForceFinishRitase, authMW, devMW)
}

// RegisterRoutes memasang route armada di grup yang diberikan (butuh auth).
func (h *Handler) RegisterRoutes(g *echo.Group, authMW echo.MiddlewareFunc) {
	g.GET("/armada/kendaraan", h.ListKendaraan, authMW)
	g.GET("/armada/driver", h.ListDriver, authMW)

	g.GET("/armada/ritase", h.ListRitase, authMW)
	g.GET("/armada/ritase/:id", h.GetRitase, authMW)
	g.GET("/armada/ritase/:id/gps-history", h.GetGpsHistory, authMW)
	g.POST("/armada/ritase", h.CreateRitase, authMW)
	g.POST("/armada/ritase/:id/status", h.UpdateStatus, authMW)
	g.PATCH("/armada/ritase/:id/muatan", h.UpdateMuatan, authMW)

	g.GET("/armada/tracking", h.ListTracking, authMW)
	g.POST("/armada/tracking", h.CreateTracking, authMW)
	g.GET("/armada/tracking/map", h.GetTrackingMap, authMW)
	g.GET("/armada/tracking/history", h.GetTrackingHistory, authMW)
	g.GET("/armada/tracking/muatan-detail", h.GetMuatanDetail, authMW)

	g.POST("/armada/implan/barang", h.SaveImplanBarang, authMW)
	g.GET("/armada/implan/:id/history", h.GetImplanBarangHistory, authMW)

	g.POST("/armada/implant/barang", h.SaveImplanBarang, authMW)
	g.POST("/armada/implant/manual-confirm", h.ManualConfirmImplant, authMW)
	g.GET("/armada/implant/:id/history", h.GetImplantBarangHistory, authMW)

	g.GET("/armada/pickup/drivers", h.ListDriverPickups, authMW)
	g.GET("/armada/pickup/history", h.ListAllDriverPickupHistory, authMW)
	g.POST("/armada/pickup/barang", h.SaveDriverPickupBarang, authMW)
	g.POST("/armada/pickup/batch", h.SaveDriverPickupBatch, authMW)
	g.GET("/armada/pickup/:id/history", h.GetDriverPickupHistory, authMW)

	g.PATCH("/armada/export-excel/row", h.UpdateExportExcelRow, authMW, RequireExportEditRoles())
}
