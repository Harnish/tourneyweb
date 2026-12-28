package webhandler

import (
	"bytes"
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gorilla/csrf"
	"github.com/Harnish/tourneyweb/mydb"
	"github.com/microcosm-cc/bluemonday"
)

//go:embed templates
var templateFS embed.FS

var tmpl *template.Template

// richText allows the formatting the Quill editors produce (plus ordinary images and tables)
// and drops scripts, event handlers, inline styles and embeds.
var richText = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^ql-[a-z0-9-]+$`)).Globally()
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}()

// cleanHTML sanitizes director-entered HTML. It runs when a page is shown, not when it is
// saved, so text stored before this existed is covered too.
func cleanHTML(s string) string { return richText.Sanitize(s) }

func init() {
	tmpl = template.Must(template.New("").Funcs(template.FuncMap{
		// dict builds the argument for a template that needs more than one value.
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"ordinal": func(n int) string {
			suffix := "th"
			if n%100 < 11 || n%100 > 13 {
				switch n % 10 {
				case 1:
					suffix = "st"
				case 2:
					suffix = "nd"
				case 3:
					suffix = "rd"
				}
			}
			return strconv.Itoa(n) + suffix
		},
		"inc": func(i int) int { return i + 1 },
		"dec": func(i int) int { return i - 1 },
		"htmlSafe":  func(s string) template.HTML { return template.HTML(cleanHTML(s)) },
		"cleanHTML": cleanHTML,
		"formatTime": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.Format("Jan 2, 2006 3:04 PM")
		},
		"formatDateTimeLocal": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.Format("2006-01-02T15:04")
		},
	}).ParseFS(templateFS,
		"templates/*.html",
		"templates/admin/*.html",
		"templates/auth/*.html",
		"templates/manage/*.html",
	))
}

type baseData struct {
	CSRFField  template.HTML
	Tournament mydb.Tournament
	User       TWUser
	FollowSet  map[string]bool // "kind:id" the logged-in user follows; set by followBase
	Here       string          // current path and query, used as the follow buttons' next=
	LiveVersion string         // see Env.liveVersion; set on pages that refresh their scores
}

// IsAdmin is callable from templates as {{if .IsAdmin}}.
func (b baseData) IsAdmin() bool { return b.User.IsAdmin }

func newBase(r *http.Request) baseData {
	return baseData{
		CSRFField: csrf.TemplateField(r),
		User:      userFromContext(r.Context()),
	}
}

func newBaseWithTournament(r *http.Request, t mydb.Tournament) baseData {
	return baseData{
		CSRFField:  csrf.TemplateField(r),
		Tournament: t,
		User:       userFromContext(r.Context()),
	}
}

type notificationsData struct {
	baseData
	Items []mydb.Notification
}

type profileData struct {
	baseData
	IsUmpire     bool
	CertURL      string
	HasCertImage bool
	Saved        bool
	MuteScoreNotices bool
	MuteFollowAlerts bool
	LinkedOn     string // e.g. "Oct 16, 2026"; empty if nothing linked
	ExpiresOn    string // yyyy-mm-dd for the date input
	Expired      bool
}

type divisionTeamRow struct {
	mydb.Team
	GamesPlayed int
}

type indexData struct {
	baseData
	Q             string
	Leagues       []mydb.Tournament
	Results       []mydb.Tournament
	ComingUp      []mydb.Tournament
	Recent        []mydb.Tournament
	Future        []mydb.Tournament
	Past          []mydb.Tournament
	FuturePage    int
	PastPage      int
	FutureTotal   int
	PastTotal     int
	FutureHasPrev bool
	FutureHasNext bool
	PastHasPrev   bool
	PastHasNext   bool
	SiteNews      []mydb.NewsItem
}

type tournamentData struct {
	baseData
	LeagueOf mydb.Tournament   // for a playoff: its published league
	Playoffs []mydb.Tournament // for a league: its published playoff tournaments
	Divisions []mydb.Division
	Teams     map[int][]mydb.Team
	News      []mydb.NewsItem
	Fields    []mydb.Location
	RegOpen   bool
}

type tournamentFieldsData struct {
	baseData
	Fields []mydb.Location
}

type adminTournamentsData struct {
	baseData
	Tournaments []mydb.Tournament
	AllCriteria []CriterionUIRow
}

type adminTournamentViewData struct {
	baseData
	DisableDelete bool
}

type divisionData struct {
	baseData
	Division     mydb.Division
	Teams        []divisionTeamRow
	Games        []mydb.Game
	RankingLabel string
}

type teamData struct {
	baseData
	Team    mydb.Team
	Card    teamCard
	Players []mydb.Player
}

type myTeamsData struct {
	baseData
	Cards []teamCard
}

type teamSheetData struct {
	baseData
	Team    mydb.Team
	Players []mydb.Player
}

type rosterData struct {
	baseData
	Team          mydb.Team
	Players       []mydb.Player
	DisableDelete bool
}

type rosterEditData struct {
	baseData
	Team   mydb.Team
	Player mydb.Player
	IsNew  bool
}

type gamesData struct {
	baseData
	Games       []mydb.Game
	UmpireGames map[int]bool // games the logged-in user is assigned to umpire (not declined)
}

type calendarDay struct {
	Date    time.Time
	InMonth bool
	Games   []mydb.Game
}

type calendarData struct {
	baseData
	MonthLabel string
	Weeks      [][]calendarDay
	PrevMonth  string
	NextMonth  string
	WebcalURL  template.URL
	GoogleURL  string
	Today      string // "2006-01-02", for highlighting today's cell
}

type loginData struct {
	baseData
	Error string
	Next  string
}

type helpData struct {
	baseData
}

type aboutData struct {
	baseData
}

type adminDivisionsData struct {
	baseData
	Divisions     []mydb.Division
	Brackets      map[int]mydb.Bracket
	DisableDelete bool
}

type adminDivisionViewData struct {
	baseData
	Division      mydb.Division
	DivisionID    int
	Teams         []mydb.Team
	Games         []mydb.Game
	DisableDelete bool
}

type adminTeamsData struct {
	baseData
	Divisions       []mydb.Division
	TeamsByDivision map[int][]mydb.Team
	DisableDelete   bool
}

type createGameData struct {
	baseData
	DivisionID    int
	Division      mydb.Division
	Teams         []mydb.Team
	Games         []mydb.Game
	Locations     []mydb.Location
	DisableDelete bool
	Ump slotBlock
	Roles roleSlotBlock
}

type scoreGameData struct {
	baseData
	Game         mydb.Game
	ScoreOptions []int
}

type adminGamesData struct {
	baseData
	Games         []mydb.Game
	DisableDelete bool
}

type editTournamentData struct {
	baseData
}

type newTournamentData struct {
	baseData
	AllCriteria []CriterionUIRow
}

type editDivisionData struct {
	baseData
	Division mydb.Division
}

type editTeamData struct {
	baseData
	Team      mydb.Team
	Divisions []mydb.Division
}

type editGameData struct {
	baseData
	Game      mydb.Game
	Teams     []mydb.Team
	Divisions []mydb.Division
	Locations []mydb.Location
	Ump slotBlock
	Roles roleSlotBlock
}

// Auth template data types
type registerData struct {
	baseData
	Error string
}

type verifyData struct {
	baseData
	Success bool
	Error   string
}

type passwordResetData struct {
	baseData
	Error   string
	Success bool
}

type passwordResetConfirmData struct {
	baseData
	Token string
	Error string
}

// Role management
type manageRolesData struct {
	baseData
	Roles   []mydb.TournamentRole
	Users   map[int]mydb.User
	Teams   []mydb.Team
	Error   string
	Success string
}

type adminLocationsData struct {
	baseData
	Locations     []mydb.Location
	LocationsJSON template.JS
	DisableDelete bool
}

type editLocationData struct {
	baseData
	Location     mydb.Location
	LocationJSON template.JS
}

type mapViewData struct {
	baseData
	Locations     []mydb.Location
	LocationsJSON template.JS
}

type errorData struct {
	baseData
	Title   string
	Message string
}

type manageDashboardData struct {
	baseData
	IsDraft      bool
	IsLeague     bool
	CanPlayoff   bool
	Playoffs     []mydb.Tournament
	AllCriteria  []CriterionUIRow
	HasDivisions bool
}

type managePublishData struct {
	baseData
	Error string
}

type manageDivisionsData struct {
	baseData
	Divisions     []mydb.Division
	Brackets      map[int]mydb.Bracket // division ID → bracket
	CanDoubleElim map[int]bool         // division ID → team count is exact power of 2
	DisableDelete bool
}

type manageDivisionEditData struct {
	baseData
	Division      mydb.Division
	AllCriteria   []CriterionUIRow
	UmpiresNeeded int
	PayPerGame    string // e.g. "75.00"; empty = no rate
	RoleNeeds     []roleNeedRow
}

type manageExtraRolesData struct {
	baseData
	Roles         []mydb.ExtraRole
	DisableDelete bool
}

type manageUmpiresData struct {
	baseData
	Rows []manageUmpireRow
}

type manageBracketSeedData struct {
	baseData
	Division mydb.Division
	Bracket  mydb.Bracket
	Seeds    []mydb.BracketSeed
}

type bracketRound struct {
	Label      string
	Games      []mydb.BracketGame
	Connectors []struct{} // one entry per game; range over to render connector lines
}

type bracketData struct {
	baseData
	Division     mydb.Division
	Bracket      mydb.Bracket
	Rounds       []bracketRound
	LosersRounds []bracketRound
	FinalRounds  []bracketRound
	SeedLabel    string
}

type manageTeamsData struct {
	baseData
	Divisions       []mydb.Division
	TeamsByDivision map[int][]mydb.Team
	DisableDelete   bool
	SeasonStarted   bool // a league whose season has started: teams can't be added
	CanOverride     bool // admin or the league's director may add a late team anyway
}

type manageTeamEditData struct {
	baseData
	Team      mydb.Team
	Divisions []mydb.Division
}

type manageLocationsData struct {
	baseData
	Locations     []mydb.Location
	DisableDelete bool
}

type manageLocationEditData struct {
	baseData
	Location     mydb.Location
	LocationJSON template.JS
}

type manageCreateGameData struct {
	baseData
	DivisionID    int
	Division      mydb.Division
	Teams         []mydb.Team
	Games         []mydb.Game
	Locations     []mydb.Location
	DisableDelete bool
	Ump slotBlock
	Roles roleSlotBlock
}

type manageEditGameData struct {
	baseData
	Game      mydb.Game
	Teams     []mydb.Team
	Divisions []mydb.Division
	Locations []mydb.Location
	Ump slotBlock
	Roles roleSlotBlock
}

type adminQueueData struct {
	baseData
	Drafts     []mydb.Tournament
	IssuedCode string
	IssuedFor  string
}

type newsListData struct {
	baseData
	News          []mydb.NewsItem
	DisableDelete bool
}

type newsEditData struct {
	baseData
	Item mydb.NewsItem
}

func (me *Env) renderError(w http.ResponseWriter, r *http.Request, status int, title, message string) {
	w.WriteHeader(status)
	me.render(w, "error", errorData{
		baseData: newBase(r),
		Title:    title,
		Message:  message,
	})
}

func (me *Env) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		slog.Error("template error", "name", name, "err", err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}
