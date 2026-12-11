package main

import (
	"context"
	"log"
	"time"

	"github.com/labstack/echo/v4"

	adminpkg "backend/internal/admin"
	"backend/internal/armada"
	"backend/internal/auth"
	"backend/internal/config"
	"backend/internal/dashboard"
	"backend/internal/database"
	"backend/internal/driver"
	"backend/internal/dropper"
	"backend/internal/eventbus"
	"backend/internal/gudang"
	"backend/internal/kapten"
	"backend/internal/kendaraan"
	"backend/internal/mobile_api"
	"backend/internal/muatan"
	appJWT "backend/internal/pkg/jwt"
	appMiddleware "backend/internal/pkg/middleware"
	"backend/internal/pkg/response"
	"backend/internal/realtime"
	"backend/internal/seller"
	"backend/internal/tracking"
	"backend/internal/utilisasi"
)

func main() {
	ctx := context.Background()
	cfg := config.Load()

	// koneksi ke Supabase (PostgreSQL)
	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("koneksi database gagal: %v", err)
	}
	defer db.Close()
	log.Println("berhasil konek ke database")

	// Ensure database schema columns exist
	_, _ = db.Exec(ctx, `
		ALTER TABLE ritase_event ADD COLUMN IF NOT EXISTS nama_lokasi VARCHAR(255);
		ALTER TABLE armada_tracking ADD COLUMN IF NOT EXISTS nama_lokasi VARCHAR(255);
		ALTER TABLE input_kapten ADD COLUMN IF NOT EXISTS id_gudang BIGINT REFERENCES gudang(id_gudang);
		ALTER TABLE konfirmasi_penjemputan ADD COLUMN IF NOT EXISTS id_gudang BIGINT REFERENCES gudang(id_gudang);
		ALTER TABLE seller ADD COLUMN IF NOT EXISTS is_dropper BOOLEAN NOT NULL DEFAULT FALSE;
		CREATE TABLE IF NOT EXISTS dropper_input (
			id BIGSERIAL PRIMARY KEY,
			id_seller BIGINT NOT NULL,
			nama_seller VARCHAR NOT NULL,
			jenis_ritase VARCHAR NOT NULL DEFAULT 'outgoing',
			ritase_ke INTEGER NOT NULL CHECK (ritase_ke BETWEEN 1 AND 3),
			jumlah_awb INTEGER NOT NULL DEFAULT 0 CHECK (jumlah_awb >= 0),
			jumlah_awb_hv INTEGER NOT NULL DEFAULT 0 CHECK (jumlah_awb_hv >= 0),
			catatan TEXT,
			tanggal DATE NOT NULL DEFAULT ((CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Jakarta')::DATE),
			id_user BIGINT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT dropper_input_jumlah_check CHECK (jumlah_awb + jumlah_awb_hv > 0)
		);
		CREATE INDEX IF NOT EXISTS idx_dropper_input_tanggal_rit ON dropper_input (tanggal, ritase_ke);
		CREATE INDEX IF NOT EXISTS idx_dropper_input_seller ON dropper_input (id_seller);
		CREATE TABLE IF NOT EXISTS day_category_override (
			tanggal DATE PRIMARY KEY,
			kategori VARCHAR(10) NOT NULL CHECK (kategori IN ('peak','normal','low')),
			keterangan TEXT,
			created_by BIGINT,
			updated_by BIGINT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS idx_day_category_override_kategori ON day_category_override (kategori);
	`)

	// Auto-recalculate armada_tracking muatan dari ritase_event (sync data)
	if _, err := db.Exec(ctx, `
		UPDATE armada_tracking at SET
			jumlah_koli = COALESCE(sub.koli, 0),
			jumlah_ecer = COALESCE(sub.ecer, 0),
			jumlah_high_value = COALESCE(sub.hv, 0)
		FROM (
			SELECT id_ritase,
			       sum(jumlah_koli) AS koli,
			       sum(jumlah_ecer) AS ecer,
			       sum(jumlah_high_value) AS hv
			FROM ritase_event
			WHERE status = 'Bongkar Muat Barang'
			GROUP BY id_ritase
		) sub
		WHERE at.id_ritase = sub.id_ritase
	`); err != nil {
		log.Printf("[STARTUP] warning: gagal sync muatan armada_tracking: %v", err)
	} else {
		log.Println("[STARTUP] armada_tracking muatan tersync dari ritase_event")
	}

	// Cleanup status armada_tracking yang stale (sisa ritase kemarin/belum selesai)
	if _, err := db.Exec(ctx, `
		UPDATE armada_tracking SET status = NULL
		WHERE status IS NOT NULL
		  AND id_ritase IN (
			SELECT id_ritase FROM ritase
			WHERE status = 'selesai'
			   OR tanggal < (now() AT TIME ZONE 'Asia/Jakarta')::date
		  )
	`); err != nil {
		log.Printf("[STARTUP] warning: gagal cleanup stale status: %v", err)
	} else {
		log.Println("[STARTUP] armada_tracking stale status cleaned up")
	}

	// Cleanup id_ritase di armada_tracking yang sudah selesai atau tanggal kemarin
	if _, err := db.Exec(ctx, `
		UPDATE armada_tracking SET id_ritase = NULL
		WHERE id_ritase IS NOT NULL
		  AND id_ritase IN (
			SELECT id_ritase FROM ritase
			WHERE status = 'selesai'
			   OR tanggal < (now() AT TIME ZONE 'Asia/Jakarta')::date
		  )
	`); err != nil {
		log.Printf("[STARTUP] warning: gagal cleanup stale id_ritase: %v", err)
	} else {
		log.Println("[STARTUP] armada_tracking stale id_ritase cleaned up")
	}

	// Event bus untuk komunikasi instan antar modul
	eventBus := eventbus.New()

	// JWT manager (secret dari env, TTL 24 jam)
	jwtManager := appJWT.NewManager(cfg.JWTSecret, 24*time.Hour)

	// modul auth (web): login JWT + me + logout
	authRepo := auth.NewRepository(db)
	authSvc := auth.NewService(authRepo, jwtManager)
	authH := auth.NewHandler(authSvc, eventBus)
	authMW := appMiddleware.Auth(jwtManager)

	// modul web: armada + dashboard
	armadaRepo := armada.NewRepository(db)
	armadaSvc := armada.NewService(armadaRepo, cfg.TrackingOfflineMin, cfg.SessionOfflineHours, cfg.SessionRequired)
	armadaH := armada.NewHandler(armadaSvc, eventBus)

	dashRepo := dashboard.NewRepository(db, cfg.TrackingOfflineMin, cfg.SessionOfflineHours, cfg.SessionRequired)
	dashSvc := dashboard.NewService(dashRepo)
	dashH := dashboard.NewHandler(dashSvc)

	// ── REALTIME SSE: gabung summary + analisis + map jadi 1 snapshot ──
	rtProvider := &liveProvider{dash: dashSvc, arm: armadaSvc}
	rtHub := realtime.NewHub(rtProvider, time.Duration(cfg.RealtimeIntervalMs)*time.Millisecond, eventBus)
	rtH := realtime.NewHandler(rtHub)

	// modul mobile: seller, driver, kendaraan, tracking
	sellerRepo := seller.NewRepository(db)
	sellerSvc := seller.NewService(sellerRepo)
	_ = sellerSvc

	driverRepo := driver.NewRepository(db)
	driverSvc := driver.NewService(driverRepo)
	_ = driverSvc

	kendaraanRepo := kendaraan.NewRepository(db)
	kendaraanSvc := kendaraan.NewService(kendaraanRepo)
	_ = kendaraanSvc

	trackingRepo := tracking.NewRepository(db)
	trackingSvc := tracking.NewService(trackingRepo)
	_ = trackingSvc

	e := echo.New()
	appMiddleware.Setup(e)

	// health check: bukti server hidup & database nyambung
	e.GET("/health", func(c echo.Context) error {
		if err := db.Ping(c.Request().Context()); err != nil {
			return response.Error(c, 503, "database tidak bisa dijangkau")
		}
		return response.OK(c, map[string]string{
			"status":  "up",
			"version": "0.1.0",
		})
	})

	// Inisialisasi API Handler Mobile milik Whisnu
	handler := mobile_api.NewAPIHandler(db, eventBus, cfg.TrackerAPIKey)

	// Kapten handler (seller implant)
	kaptenH := kapten.NewHandler(db, eventBus, jwtManager)

	v1 := e.Group("/api/v1")
	v1.GET("/sellers", handler.GetSellers)
	v1.GET("/drivers", handler.GetDrivers)
	v1.GET("/vehicles", handler.GetVehicles)
	v1.GET("/app/version", handler.GetAppVersion)

	// Serve static uploads (manifest photos, etc.)
	e.Static("/uploads", "./uploads")

	// Endpoint driver mobile — WAJIB JWT (Authorization: Bearer). Tanpa token → 401.
	// Ini menutup celah "ghost GPS": siapa pun tidak bisa mengirim posisi palsu.
	// Catatan: app mobile harus login via /auth/login dulu untuk dapat JWT.
	v1.GET("/driver/active-ritase", handler.GetActiveRitase, authMW)
	v1.POST("/driver/tracking", handler.PostTracking, authMW)
	v1.POST("/driver/start-free-trip", handler.StartFreeTrip, authMW)
	v1.POST("/driver/add-stop", handler.AddRitaseStop, authMW)
	v1.POST("/driver/finish-ritase", handler.FinishRitase, authMW)
	v1.POST("/driver/trip-status", handler.PostTripStatus, authMW)
	v1.POST("/driver/upload-manifest", handler.UploadManifest, authMW)
	v1.POST("/driver/reset-test-ritase", handler.ResetTestRitase, authMW)
	v1.GET("/driver/history-ritase", handler.GetDriverHistoryRitase, authMW)
	v1.GET("/driver/history-ritase/:id", handler.GetDriverHistoryDetail, authMW)

	// Kapten endpoints (seller implant) — butuh JWT + role kapten
	kaptenH.RegisterRoutes(v1, authMW, appMiddleware.RequireRoles("kapten"))

	// Muatan gudang (koor gudang) — butuh JWT + role koor_gudang/admin
	gudangH := gudang.NewHandler(db, eventBus)
	gudangH.RegisterRoutes(v1, authMW, appMiddleware.RequireRoles("koor_gudang", "admin"))
	gudangH.RegisterReadRoutes(v1, authMW, appMiddleware.RequireRoles("tower_control", "developer", "direktur", "koor_gudang"))

	// Input muatan dropper (seller drop langsung ke gudang) — tower_control/developer.
	// Riwayat dropper juga bisa dibaca koor_gudang (read-only).
	dropperH := dropper.NewHandler(db)
	dropperH.RegisterReadRoutes(v1, authMW, appMiddleware.RequireRoles("tower_control", "developer", "koor_gudang"))
	dropperH.RegisterRoutes(v1, authMW, appMiddleware.RequireRoles("tower_control", "developer"))

	// Rekap Total Muatan (implan + driver pickup + dropper) — tower_control/developer
	muatanH := muatan.NewHandler(db)
	muatanH.RegisterRoutes(v1, authMW, appMiddleware.RequireRoles("tower_control", "developer", "direktur"))

	// Utilisasi Muatan — read: tower_control/developer/direktur, write: tower_control/developer
	utilisasiH := utilisasi.NewHandler(db)
	utilisasiH.RegisterRoutes(
		v1,
		authMW,
		appMiddleware.RequireRoles("tower_control", "developer", "direktur"),
		appMiddleware.RequireRoles("tower_control", "developer"),
	)

	// GPS tracker hardware — sumber posisi cadangan saat HP mati.
	// Tanpa JWT (device tidak login), dilindungi header X-Tracker-Key.
	v1.POST("/tracker/gps", handler.PostTrackerGPS)

	// Admin Ritase Endpoints (Tower Control Web) — butuh JWT + role admin
	adminMW := []echo.MiddlewareFunc{authMW, appMiddleware.RequireRoles("admin")}

	// modul admin: CRUD master data + user management
	adminRepo := adminpkg.NewRepository(db)
	adminSvc := adminpkg.NewService(adminRepo)
	adminH := adminpkg.NewHandler(adminSvc)

	// ── READ-ONLY RITASE ENDPOINTS (semua role web bisa baca) ──
	v1.GET("/ritases", handler.AdminGetRitases, authMW)
	v1.GET("/master-options", handler.AdminGetMasterOptions, authMW)
	v1.GET("/manifest-photos", handler.AdminGetManifestPhotos, authMW)
	v1.GET("/manifest-konfirmasi-penjemputan", handler.AdminGetKonfirmasiPenjemputan, authMW)
	v1.GET("/ritase/generate/preview", handler.AdminPreviewGenerateDailyRitase, authMW)

	// ── RITASE WRITE ENDPOINTS (admin + direktur + tower_control + kapten) ──
	ritaseWriteMW := []echo.MiddlewareFunc{authMW, appMiddleware.RequireRoles("admin", "direktur", "tower_control", "kapten")}
	ritaseWrite := v1.Group("/ritase", ritaseWriteMW...)
	ritaseWrite.POST("/generate", handler.AdminGenerateDailyRitase)
	ritaseWrite.POST("", handler.AdminCreateRitase)
	ritaseWrite.PUT("/:id", handler.AdminUpdateRitase)
	ritaseWrite.DELETE("/:id", handler.AdminDeleteRitase)

	// ── JADWAL CONFIG ENDPOINTS (admin + direktur + tower_control) ──
	jadwalConfig := v1.Group("/jadwal-config", ritaseWriteMW...)
	jadwalConfig.GET("", handler.GetJadwalConfig)
	jadwalConfig.POST("/jam", handler.CreateJamRitase)
	jadwalConfig.PUT("/jam/:id", handler.UpdateJamRitase)
	jadwalConfig.DELETE("/jam/:id", handler.DeleteJamRitase)
	jadwalConfig.POST("/driver-jenis", handler.CreateDriverJenis)
	jadwalConfig.DELETE("/driver-jenis/:id", handler.DeleteDriverJenis)
	jadwalConfig.POST("/template", handler.CreateRouteTemplate)
	jadwalConfig.PUT("/template/:id", handler.UpdateRouteTemplate)
	jadwalConfig.DELETE("/template/:id", handler.DeleteRouteTemplate)

	// Admin CRUD master data + user management (hanya admin)
	admin := v1.Group("/admin", adminMW...)
	admin.POST("/ritase/:id/unlink-kapten", handler.AdminUnlinkRitaseKapten)
	adminH.RegisterRoutes(admin)

	// ── ROUTE AUTH WEB (login JWT + me + logout) ──
	authH.RegisterRoutes(v1, authMW)

	// ── ROUTE WEB: ARMADA + DASHBOARD (butuh token JWT) ──
	armadaH.RegisterRoutes(v1, authMW)
	armadaH.RegisterDeveloperRoutes(v1, authMW, appMiddleware.RequireRoles("developer"))
	dashH.RegisterRoutes(v1, authMW)

	// ── REALTIME SSE (butuh token JWT) ──
	v1.GET("/realtime/live", rtH.Stream, authMW)
	go rtHub.Run(ctx)

	log.Printf("server jalan di :%s", cfg.Port)
	e.Logger.Fatal(e.Start(":" + cfg.Port))
}

// liveProvider menggabungkan snapshot dashboard + armada untuk SSE.
type liveProvider struct {
	dash *dashboard.Service
	arm  *armada.Service
}

func (p *liveProvider) GetSnapshot(ctx context.Context) (map[string]any, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	summary, err := p.dash.GetSummary(queryCtx)
	if err != nil {
		return nil, err
	}

	analisis, err := p.dash.GetAnalisis(queryCtx)
	if err != nil {
		return nil, err
	}

	tracking, err := p.arm.GetTrackingMap(queryCtx)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"summary":  summary,
		"analisis": analisis,
		"map":      tracking,
	}, nil
}
