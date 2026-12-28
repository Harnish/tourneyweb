package main

import (
	"context"
	"encoding/hex"
	_ "embed"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the container image has no zone files

	"github.com/gorilla/csrf"
	"github.com/julienschmidt/httprouter"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/Harnish/tourneyweb/webhandler"
)

//go:embed Banner.png
var defaultBanner []byte

//go:embed style.css
var defaultCSS []byte

//go:embed sort.js
var defaultJS []byte

//go:embed favicon.ico
var defaultFavico []byte

var banner []byte

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg := LoadConfig("tourneyweb.conf")
	db := mydb.New(cfg.Database, cfg.Debug)
	email := webhandler.NewEmailService(
		cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUsername, cfg.SMTPPassword,
		cfg.FromEmail, cfg.BaseURL,
	)
	wh := webhandler.New(db, email, cfg.DisableDelete, cfg.DisableEmailVerification, cfg.BaseURL)
	if cfg.Timezone != "" {
		zone, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			slog.Error("timezone config: use a name like America/New_York", "err", err)
			os.Exit(1)
		}
		wh.Zone = zone
	}
	slog.Info("listening", "port", cfg.Port)
	LoadBanner(cfg.BannerImagePath)

	router := httprouter.New()
	// Health check
	router.GET("/healthz", func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		w.WriteHeader(http.StatusOK)
	})
	// Static assets
	router.GET("/style.css", PrintCSS)
	router.GET("/sort.js", PrintJS)
	router.GET("/favicon.ico", PrintFavIco)
	router.GET("/img/topimage.jpg", PrintBannerLogo)
	router.GET("/help", wh.HelpPage)
	router.GET("/about", wh.AboutPage)
	// Auth routes
	router.GET("/login", wh.LoginForm)
	router.POST("/login", wh.Login)
	router.GET("/register", wh.RegisterForm)
	router.POST("/register", wh.Register)
	router.GET("/verify", wh.VerifyEmail)
	router.POST("/resend-verification", wh.ResendVerification)
	router.GET("/password-reset", wh.PasswordResetForm)
	router.POST("/password-reset", wh.PasswordReset)
	router.GET("/password-reset/confirm", wh.PasswordResetConfirmForm)
	router.POST("/password-reset/confirm", wh.PasswordResetConfirm)
	router.POST("/logout", wh.Logout)
	router.GET("/notifications", wh.Notifications)
	router.POST("/notifications/read-all", wh.NotificationsReadAll)
	router.GET("/notifications/:id", wh.NotificationOpen)
	router.GET("/profile", wh.Profile)
	router.POST("/profile", wh.Profile)
	router.GET("/umpires/:uid/certificate", wh.UmpireCertificate)
	router.POST("/follow", wh.Follow)
	router.POST("/unfollow", wh.Unfollow)
	router.GET("/following", wh.Following)
	router.GET("/unfollow", wh.UnfollowTokenPage)
	router.POST("/unfollow/token", wh.UnfollowTokenDo)
	router.GET("/umpire", wh.UmpireGames)
	router.POST("/umpire/tournaments/:tid/available", wh.UmpireAvailable)
	router.POST("/umpire/tournaments/:tid/withdraw", wh.UmpireWithdraw)
	router.POST("/umpire/games/:gid/slots/:slot", wh.UmpireRespond)
	router.POST("/umpire/games/:gid/roles/:rid/slots/:slot", wh.RoleRespond)
	// Public routes
	router.GET("/", wh.TournamentList)
	// Self-service tournament creation (requires login, enforced in handler)
	router.GET("/create-tournament", wh.NewTournamentForm)
	router.POST("/create-tournament", wh.NewTournament)
	router.GET("/tournaments/:tid", wh.TournamentHome)
	router.GET("/tournaments/:tid/divisions/:did", wh.PrintDivision)
	router.GET("/tournaments/:tid/divisions/:did/bracket", wh.PrintBracket)
	router.GET("/tournaments/:tid/teams/:teamid", wh.ShowTeam)
	router.GET("/tournaments/:tid/teams/:teamid/qr.png", wh.TeamQRCode)
	router.GET("/tournaments/:tid/teams/:teamid/sheet", wh.TeamSheet)
	router.GET("/tournaments/:tid/teams/:teamid/gc-qr.png", wh.TeamGameChangerQR)
	router.GET("/tournaments/:tid/games", wh.Games)
	router.GET("/tournaments/:tid/calendar", wh.Calendar)
	router.GET("/tournaments/:tid/calendar.ics", wh.TournamentCalendar)
	router.GET("/tournaments/:tid/teams/:teamid/calendar.ics", wh.TeamCalendar)
	router.GET("/tournaments/:tid/print", wh.PrintSchedule)
	router.GET("/tournaments/:tid/live", wh.Live)
	router.GET("/my-teams", wh.MyTeams)
	router.GET("/tournaments/:tid/extras", wh.TournamentExtras)
	router.GET("/tournaments/:tid/fields", wh.TournamentFields)
	router.GET("/map", wh.MapView)
	// Coach and umpire score entry (authorization is checked in the handlers)
	router.GET("/tournaments/:tid/coach/games/:gid/score", wh.CoachScore)
	router.POST("/tournaments/:tid/coach/games/:gid/score", wh.CoachScore)
	router.GET("/tournaments/:tid/umpire/games/:gid/score", wh.UmpireScoreEntry)
	router.POST("/tournaments/:tid/umpire/games/:gid/score", wh.UmpireScoreEntry)
	// Score routes (directors + staff)
	router.GET("/tournaments/:tid/score/games/:gid", wh.ScoreGame)
	router.POST("/tournaments/:tid/score/games/:gid", wh.RecordScore)
	// Director manage routes
	router.GET("/tournaments/:tid/manage/publish", wh.ManagePublish)
	router.POST("/tournaments/:tid/manage/publish", wh.ManagePublish)
	router.GET("/tournaments/:tid/manage", wh.ManageDashboard)
	router.POST("/tournaments/:tid/manage", wh.ManageDashboard)
	router.GET("/tournaments/:tid/manage/gameday", wh.ManageGameDay)
	router.POST("/tournaments/:tid/manage/gameday", wh.ManageGameDay)
	router.GET("/tournaments/:tid/manage/message", wh.ManageMessage)
	router.POST("/tournaments/:tid/manage/message", wh.ManageMessage)
	router.GET("/tournaments/:tid/manage/extras", wh.ManageExtras)
	router.POST("/tournaments/:tid/manage/extras", wh.ManageExtras)
	router.GET("/tournaments/:tid/manage/roles", wh.ManageRoles)
	router.POST("/tournaments/:tid/manage/roles", wh.AssignRole)
	router.POST("/tournaments/:tid/manage/invite", wh.InviteUser)
	router.POST("/tournaments/:tid/manage/roles/:uid/remove", wh.RemoveRole)
	router.GET("/tournaments/:tid/manage/divisions", wh.ManageDivisions)
	router.POST("/tournaments/:tid/manage/divisions", wh.ManageDivisions)
	router.GET("/tournaments/:tid/manage/divisions/:did/edit", wh.ManageDivisionEdit)
	router.POST("/tournaments/:tid/manage/divisions/:did/edit", wh.ManageDivisionEdit)
	router.POST("/tournaments/:tid/manage/divisions/:did/delete", wh.ManageDivisionDelete)
	router.GET("/tournaments/:tid/register", wh.RegisterTeam)
	router.POST("/tournaments/:tid/register", wh.RegisterTeam)
	router.POST("/tournaments/:tid/register/:rid/withdraw", wh.WithdrawRegistration)
	router.GET("/tournaments/:tid/manage/registration", wh.ManageRegistration)
	router.POST("/tournaments/:tid/manage/registration", wh.ManageRegistration)
	router.POST("/tournaments/:tid/manage/registration/:rid", wh.ManageRegistrationDecide)
	router.GET("/tournaments/:tid/manage/import-teams", wh.ManageImportTeams)
	router.POST("/tournaments/:tid/manage/import-teams", wh.ManageImportTeams)
	router.GET("/tournaments/:tid/manage/teams", wh.ManageTeams)
	router.POST("/tournaments/:tid/manage/teams", wh.ManageTeams)
	router.GET("/tournaments/:tid/manage/teams/:teamid/edit", wh.ManageTeamEdit)
	router.POST("/tournaments/:tid/manage/teams/:teamid/edit", wh.ManageTeamEdit)
	router.POST("/tournaments/:tid/manage/teams/:teamid/delete", wh.ManageTeamDelete)
	router.GET("/tournaments/:tid/manage/teams/:teamid/roster", wh.RosterList)
	router.POST("/tournaments/:tid/manage/teams/:teamid/roster/gamechanger", wh.RosterSetGameChanger)
	router.GET("/tournaments/:tid/manage/teams/:teamid/roster/new", wh.RosterAdd)
	router.POST("/tournaments/:tid/manage/teams/:teamid/roster/new", wh.RosterAdd)
	router.GET("/tournaments/:tid/manage/teams/:teamid/roster/players/:pid/edit", wh.RosterEdit)
	router.POST("/tournaments/:tid/manage/teams/:teamid/roster/players/:pid/edit", wh.RosterEdit)
	router.POST("/tournaments/:tid/manage/teams/:teamid/roster/players/:pid/delete", wh.RosterDelete)
	router.GET("/tournaments/:tid/manage/locations", wh.ManageLocations)
	router.POST("/tournaments/:tid/manage/locations", wh.ManageLocations)
	router.GET("/tournaments/:tid/manage/locations/:lid/edit", wh.ManageLocationEdit)
	router.POST("/tournaments/:tid/manage/locations/:lid/edit", wh.ManageLocationEdit)
	router.POST("/tournaments/:tid/manage/locations/:lid/delete", wh.ManageLocationDelete)
	router.GET("/tournaments/:tid/manage/divisions/:did/games/new", wh.ManageCreateGame)
	router.POST("/tournaments/:tid/manage/games", wh.ManageCreateGameSubmit)
	router.POST("/tournaments/:tid/manage/divisions/:did/games/generate", wh.ManageGenerateGames)
	router.GET("/tournaments/:tid/manage/games/:gid/edit", wh.ManageEditGame)
	router.POST("/tournaments/:tid/manage/games/:gid/edit", wh.ManageEditGame)
	router.POST("/tournaments/:tid/manage/games/:gid/delete", wh.ManageDeleteGame)
	router.POST("/tournaments/:tid/manage/playoff", wh.CreatePlayoff)
	router.GET("/tournaments/:tid/manage/extra-roles", wh.ManageExtraRoles)
	router.POST("/tournaments/:tid/manage/extra-roles", wh.ManageExtraRoleCreate)
	router.POST("/tournaments/:tid/manage/extra-roles/:rid/rename", wh.ManageExtraRoleRename)
	router.POST("/tournaments/:tid/manage/extra-roles/:rid/delete", wh.ManageExtraRoleDelete)
	router.GET("/tournaments/:tid/manage/users/search", wh.UserSearch)
	router.GET("/tournaments/:tid/manage/umpires", wh.ManageUmpires)
	router.POST("/tournaments/:tid/manage/umpires/:uid/verify", wh.ManageUmpireVerify)
	router.GET("/tournaments/:tid/manage/umpire-pay", wh.ManageUmpirePay)
	router.GET("/tournaments/:tid/manage/umpire-pay.csv", wh.ManageUmpirePayCSV)
	router.POST("/tournaments/:tid/manage/umpire-pay/games/:gid/slots/:slot/absent", wh.ManageUmpireAbsent)
	router.POST("/tournaments/:tid/manage/umpires/:uid/expire", wh.ManageUmpireExpire)
	router.GET("/tournaments/:tid/manage/news", wh.ManageNews)
	router.POST("/tournaments/:tid/manage/news", wh.ManageNews)
	router.GET("/tournaments/:tid/manage/news/:nid/edit", wh.ManageNewsEdit)
	router.POST("/tournaments/:tid/manage/news/:nid/edit", wh.ManageNewsEdit)
	router.POST("/tournaments/:tid/manage/news/:nid/delete", wh.ManageNewsDelete)
	router.GET("/tournaments/:tid/manage/rules", wh.ManageRules)
	router.POST("/tournaments/:tid/manage/rules", wh.ManageRules)
	router.POST("/tournaments/:tid/manage/divisions/:did/bracket/start", wh.ManageBracketStart)
	router.GET("/tournaments/:tid/manage/divisions/:did/bracket/seed", wh.ManageBracketSeed)
	router.POST("/tournaments/:tid/manage/divisions/:did/bracket/seed", wh.ManageBracketSeed)
	router.POST("/tournaments/:tid/manage/divisions/:did/bracket/lock", wh.ManageBracketLock)
	// Admin routes
	router.GET("/admin/queue", wh.TournamentQueue)
	router.GET("/admin/tournaments", wh.AdminTournaments)
	router.POST("/admin/tournaments", wh.CreateTournament)
	router.POST("/admin/tournaments/:tid/issue-code", wh.IssueCode)
	router.GET("/admin/tournaments/:tid", wh.AdminTournamentView)
	router.GET("/admin/tournaments/:tid/divisions", wh.AddDivisionForm)
	router.POST("/admin/tournaments/:tid/divisions", wh.AddDivisionForm)
	router.GET("/admin/tournaments/:tid/divisions/:did", wh.AdminDivisionView)
	router.POST("/admin/tournaments/:tid/divisions/:did/delete", wh.DeleteDivision)
	router.GET("/admin/tournaments/:tid/teams", wh.Teams)
	router.POST("/admin/tournaments/:tid/teams", wh.Teams)
	router.POST("/admin/tournaments/:tid/teams/:teamid/delete", wh.DeleteTeam)
	router.GET("/admin/tournaments/:tid/games", wh.AdminGames)
	router.GET("/admin/tournaments/:tid/divisions/:did/games/new", wh.CreateGame)
	router.POST("/admin/tournaments/:tid/games", wh.CreateGameSubmit)
	router.POST("/admin/tournaments/:tid/divisions/:did/games/generate", wh.ManageGenerateGames)
	router.GET("/admin/tournaments/:tid/games/:gid/score", wh.ScoreGame)
	router.POST("/admin/tournaments/:tid/games/:gid/score", wh.RecordScore)
	router.POST("/admin/tournaments/:tid/games/:gid/delete", wh.DelGame)
	router.GET("/admin/tournaments/:tid/edit", wh.EditTournament)
	router.POST("/admin/tournaments/:tid/edit", wh.EditTournament)
	router.GET("/admin/tournaments/:tid/divisions/:did/edit", wh.EditDivision)
	router.POST("/admin/tournaments/:tid/divisions/:did/edit", wh.EditDivision)
	router.GET("/admin/tournaments/:tid/teams/:teamid/edit", wh.EditTeam)
	router.POST("/admin/tournaments/:tid/teams/:teamid/edit", wh.EditTeam)
	router.GET("/admin/tournaments/:tid/games/:gid/edit", wh.EditGame)
	router.POST("/admin/tournaments/:tid/games/:gid/edit", wh.EditGame)
	// Admin location routes
	router.GET("/admin/locations", wh.Locations)
	router.POST("/admin/locations", wh.Locations)
	router.GET("/admin/locations/:lid/edit", wh.EditLocation)
	router.POST("/admin/locations/:lid/edit", wh.EditLocation)
	router.POST("/admin/locations/:lid/delete", wh.DeleteLocation)
	// Admin news routes
	router.GET("/admin/news", wh.AdminNews)
	router.POST("/admin/news", wh.AdminNews)
	router.GET("/admin/news/:nid/edit", wh.AdminNewsEdit)
	router.POST("/admin/news/:nid/edit", wh.AdminNewsEdit)
	router.POST("/admin/news/:nid/delete", wh.AdminNewsDelete)

	csrfKey := decodeCSRFKey(cfg.CSRFKey)
	wh.FollowSecret = csrfKey
	csrfMiddleware := csrf.Protect(csrfKey, csrf.Secure(false))
	plaintextHTTP := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, csrf.PlaintextHTTPRequest(r))
		})
	}

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: wh.RequestLogger(plaintextHTTP(csrfMiddleware(router))),
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	slog.Info("shutting down")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("forced shutdown", "err", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}

func PrintFavIco(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	w.Header().Set("Content-type", mime.TypeByExtension(".ico"))
	w.Write(defaultFavico)
}

func PrintBannerLogo(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	w.Header().Set("Content-Type", http.DetectContentType(banner))
	w.Write(banner)
}

func PrintCSS(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	w.Header().Set("Content-type", mime.TypeByExtension(".css"))
	w.Write(defaultCSS)
}

func PrintJS(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	w.Header().Set("Content-type", mime.TypeByExtension(".js"))
	w.Write(defaultJS)
}

func LoadBanner(path string) {
	banner = defaultBanner
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("banner: could not load", "path", path, "err", err)
		return
	}
	banner = data
}


func decodeCSRFKey(hexKey string) []byte {
	if hexKey == "" {
		slog.Error("csrfkey config: not set — generate with: openssl rand -hex 32")
		os.Exit(1)
	}
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		slog.Error("csrfkey config: must be a valid hex string", "err", err)
		os.Exit(1)
	}
	if len(key) != 32 {
		slog.Error("csrfkey config: must decode to exactly 32 bytes (64 hex chars)", "got", len(key))
		os.Exit(1)
	}
	return key
}
