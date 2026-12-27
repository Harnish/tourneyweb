package webhandler

import (
	"crypto/sha256"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

// maxRegistrations caps one account's undecided requests in a tournament.
const maxRegistrations = 10

// regDivision is one division with its registration settings and how full it is.
type regDivision struct {
	mydb.Division
	mydb.RegSettings
	Teams, Pending, Waitlisted int
	Closed                     string // why registration is closed; "" when open
}

// Fee is the entry fee for display, "" when there is none.
func (d regDivision) Fee() string { return payText(d.FeeCents) }

// Full reports whether a new request would join the waitlist. Pending requests hold a spot, and a
// non-empty waitlist keeps newcomers from jumping ahead of it.
func (d regDivision) Full() bool {
	return d.TeamCap > 0 && (d.Waitlisted > 0 || d.Teams+d.Pending >= d.TeamCap)
}

func (d regDivision) SpotsLeft() int { return max(d.TeamCap-d.Teams-d.Pending, 0) }

// dayBefore reports whether calendar day a is before calendar day b.
func dayBefore(a, b time.Time) bool { return a.Format(dayFormat) < b.Format(dayFormat) }

func (me *Env) regDivisions(t mydb.Tournament, regs []mydb.Registration) []regDivision {
	var out []regDivision
	for _, div := range me.DB.ReturnDivisions(t.ID) {
		d := regDivision{Division: div, RegSettings: me.DB.DivisionRegistration(div.ID), Teams: len(me.DB.ReturnTeamsByDivisionID(div.ID))}
		for _, r := range regs {
			if r.DivisionID == div.ID && r.Status == mydb.RegPending {
				d.Pending++
			}
			if r.DivisionID == div.ID && r.Status == mydb.RegWaitlisted {
				d.Waitlisted++
			}
		}
		switch {
		case !d.Open:
			d.Closed = "Not open for registration"
		case !d.Deadline.IsZero() && dayBefore(d.Deadline, time.Now()):
			d.Closed = "Registration closed " + d.Deadline.Format("Jan 2, 2006")
		case t.IsLeague() && t.Started(time.Now()):
			d.Closed = "The season has started"
		case div.Phase == "bracket":
			d.Closed = "Bracket play has started"
		}
		out = append(out, d)
	}
	return out
}

func findDivision(divs []regDivision, id int) (regDivision, bool) {
	for _, d := range divs {
		if d.Division.ID == id {
			return d, true
		}
	}
	return regDivision{}, false
}

// registrationOpen reports whether any division of the tournament takes registrations now.
func (me *Env) registrationOpen(t mydb.Tournament) bool {
	for _, d := range me.regDivisions(t, nil) {
		if d.Closed == "" {
			return true
		}
	}
	return false
}

func findRegistration(regs []mydb.Registration, id int) (mydb.Registration, bool) {
	for _, r := range regs {
		if r.ID == id {
			return r, true
		}
	}
	return mydb.Registration{}, false
}

// waiverVersion ties an acceptance to the text that was on screen.
func waiverVersion(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

type regRow struct {
	mydb.Registration
	Division string
}

func regRows(regs []mydb.Registration, divs []regDivision, keep func(mydb.Registration) bool) []regRow {
	var out []regRow
	for _, r := range regs {
		if keep(r) {
			d, _ := findDivision(divs, r.DivisionID)
			out = append(out, regRow{r, d.Division.Name})
		}
	}
	return out
}

type registerTeamData struct {
	baseData
	Divisions     []regDivision
	AnyOpen       bool
	Info, Waiver  string
	WaiverVersion string
	Mine          []regRow
	Form          mydb.Registration // what was typed, kept when there is an error
	Error, Notice string
}

// RegisterTeam is the public page where a coach asks to enter a team.
func (me *Env) RegisterTeam(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	user := userFromContext(r.Context())
	self := fmt.Sprintf("/tournaments/%d/register", t.ID)
	if r.Method == http.MethodPost && !user.LoggedIn() {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(self), http.StatusSeeOther)
		return
	}
	data := registerTeamData{baseData: newBaseWithTournament(r, t), Form: mydb.Registration{CoachName: user.Name}}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var waitlisted bool
		data.Form, waitlisted, data.Error = me.submitRegistration(r, t, user)
		if data.Error == "" {
			sent := "pending"
			if waitlisted {
				sent = "waitlisted"
			}
			http.Redirect(w, r, self+"?sent="+sent, http.StatusSeeOther)
			return
		}
		status = http.StatusBadRequest
	}
	switch r.URL.Query().Get("sent") {
	case "pending":
		data.Notice = "Registration sent. The director will review it, and you'll be notified."
	case "waitlisted":
		data.Notice = "That division is full, so your team is on the waitlist. You'll be notified when the director decides."
	case "withdrawn":
		data.Notice = "Registration withdrawn."
	}
	regs := me.DB.Registrations(t.ID)
	data.Divisions = me.regDivisions(t, regs)
	for _, d := range data.Divisions {
		data.AnyOpen = data.AnyOpen || d.Closed == ""
	}
	data.Info, data.Waiver = me.DB.RegistrationText(t.ID)
	data.WaiverVersion = waiverVersion(data.Waiver)
	if user.LoggedIn() {
		data.Mine = regRows(regs, data.Divisions, func(x mydb.Registration) bool { return x.UserID == user.ID })
	}
	w.WriteHeader(status)
	me.render(w, "registerTeam", data)
}

// submitRegistration validates and stores one request. msg is the problem to show, "" on success.
func (me *Env) submitRegistration(r *http.Request, t mydb.Tournament, user TWUser) (reg mydb.Registration, waitlisted bool, msg string) {
	line := func(name string, n int) string { return clip(strings.Join(strings.Fields(r.FormValue(name)), " "), n) }
	did, _ := strconv.Atoi(r.FormValue("division"))
	reg = mydb.Registration{TournamentID: t.ID, DivisionID: did, UserID: user.ID, Status: mydb.RegPending,
		TeamName: line("team", 80), CoachName: line("coach", 80), Phone: line("phone", 40), Notes: clip(r.FormValue("notes"), 500)}
	if t.Status == "draft" {
		return reg, false, "Registration opens once the tournament is published."
	}
	if reg.TeamName == "" || reg.CoachName == "" {
		return reg, false, "Enter the team name and the coach's name."
	}

	me.regMu.Lock()
	defer me.regMu.Unlock()
	if _, waiver := me.DB.RegistrationText(t.ID); waiver != "" {
		if r.FormValue("waiver_version") != waiverVersion(waiver) {
			return reg, false, "The waiver changed while you were filling this in. Please read it and accept it again."
		}
		reg.WaiverName, reg.WaiverText = line("waiver_name", 80), waiver
		if r.FormValue("waiver_accept") == "" || reg.WaiverName == "" {
			return reg, false, "Accept the waiver and type your full name to sign it."
		}
	}
	regs := me.DB.Registrations(t.ID)
	d, found := findDivision(me.regDivisions(t, regs), did)
	if !found {
		return reg, false, "Choose a division."
	}
	if d.Closed != "" {
		return reg, false, d.Division.Name + ": " + d.Closed + "."
	}
	mine := 0
	for _, x := range regs {
		if x.UserID != user.ID {
			continue
		}
		if x.Active() {
			mine++
		}
		if x.DivisionID == did && strings.EqualFold(x.TeamName, reg.TeamName) && (x.Active() || (x.Status == mydb.RegApproved && x.TeamID != 0)) {
			return reg, false, "You already registered " + x.TeamName + " in this division."
		}
	}
	if mine >= maxRegistrations {
		return reg, false, "You have too many registrations waiting. Contact the director to add more."
	}
	if d.Full() {
		reg.Status = mydb.RegWaitlisted
	}
	id, err := me.DB.AddRegistration(reg)
	if err != nil || id == 0 {
		return reg, false, "Your registration could not be saved. Please try again."
	}
	verb := "registered"
	if reg.Status == mydb.RegWaitlisted {
		verb = "joined the waitlist"
	}
	for _, uid := range me.directorRecipients(t.ID) {
		me.notifyUser(uid, "New team registration", fmt.Sprintf("%s (%s) %s for %s, %s.", reg.TeamName, reg.CoachName, verb, t.Name, d.Division.Name),
			fmt.Sprintf("/tournaments/%d/manage/registration", t.ID))
	}
	return reg, reg.Status == mydb.RegWaitlisted, ""
}

// WithdrawRegistration lets the person who registered take back an undecided request.
func (me *Env) WithdrawRegistration(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	user := userFromContext(r.Context())
	if !user.LoggedIn() {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, _ := strconv.Atoi(ps.ByName("rid"))
	reg, found := findRegistration(me.DB.Registrations(t.ID), id)
	if !found || reg.UserID != user.ID {
		http.NotFound(w, r)
		return
	}
	me.regMu.Lock()
	closed := me.DB.CloseRegistration(id, mydb.RegWithdrawn)
	me.regMu.Unlock()
	if !closed {
		me.renderError(w, r, http.StatusConflict, "Not withdrawn", "This registration was already decided. Contact the tournament director.")
		return
	}
	for _, uid := range me.directorRecipients(t.ID) {
		me.notifyUser(uid, "Registration withdrawn", fmt.Sprintf("%s withdrew from %s, %s.", reg.TeamName, t.Name, me.DB.ReturnDivisionByID(reg.DivisionID).Name),
			fmt.Sprintf("/tournaments/%d/manage/registration", t.ID))
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/register?sent=withdrawn", t.ID), http.StatusSeeOther)
}

type manageRegistrationData struct {
	baseData
	Divisions        []regDivision
	Waiting, Decided []regRow
	Info, Waiver     string
	Notice           string
}

var regNotices = map[string]string{
	"saved":    "Settings saved.",
	"approved": "Team added, and its coach was notified.",
	"norole":   "Team added. The person who registered already has a role in this tournament, so they were not made coach of this team.",
	"declined": "Registration declined, and the person who registered was notified.",
}

// ManageRegistration shows requests and settings; POST saves the settings.
func (me *Env) ManageRegistration(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	self := fmt.Sprintf("/tournaments/%d/manage/registration", t.ID)
	if r.Method == http.MethodPost {
		var all []mydb.RegSettings
		for _, d := range me.DB.ReturnDivisions(t.ID) {
			s, err := parseRegSettings(r, d)
			if err != nil {
				me.renderError(w, r, http.StatusBadRequest, "Settings not saved", d.Name+": "+err.Error())
				return
			}
			all = append(all, s)
		}
		me.regMu.Lock()
		for _, s := range all {
			me.DB.SetDivisionRegistration(s)
		}
		me.DB.SetRegistrationText(t.ID, clip(r.FormValue("info"), 4000), clip(r.FormValue("waiver"), 20000))
		me.regMu.Unlock()
		http.Redirect(w, r, self+"?done=saved", http.StatusSeeOther)
		return
	}
	regs := me.DB.Registrations(t.ID)
	divs := me.regDivisions(t, regs)
	data := manageRegistrationData{baseData: newBaseWithTournament(r, t), Divisions: divs, Notice: regNotices[r.URL.Query().Get("done")]}
	data.Waiting = regRows(regs, divs, mydb.Registration.Active)
	data.Decided = regRows(regs, divs, func(x mydb.Registration) bool { return !x.Active() })
	data.Info, data.Waiver = me.DB.RegistrationText(t.ID)
	me.render(w, "manageRegistration", data)
}

func parseRegSettings(r *http.Request, d mydb.Division) (mydb.RegSettings, error) {
	key := strconv.Itoa(d.ID)
	s := mydb.RegSettings{DivisionID: d.ID, Open: r.FormValue("open_"+key) != ""}
	var err error
	if v := r.FormValue("deadline_" + key); v != "" {
		if s.Deadline, err = time.Parse(dayFormat, v); err != nil {
			return s, errors.New("the deadline must be a date")
		}
	}
	if v := strings.TrimSpace(r.FormValue("cap_" + key)); v != "" {
		if s.TeamCap, err = strconv.Atoi(v); err != nil || s.TeamCap < 0 || s.TeamCap > 1000 {
			return s, errors.New("the team limit must be a number from 0 to 1000")
		}
	}
	if s.FeeCents, err = parseCents(r.FormValue("fee_" + key)); err != nil {
		return s, errors.New("the fee must be a dollar amount like 350 or 350.50")
	}
	return s, nil
}

// ManageRegistrationDecide approves, declines or marks payment on one request.
func (me *Env) ManageRegistrationDecide(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	me.regMu.Lock()
	defer me.regMu.Unlock()
	id, _ := strconv.Atoi(ps.ByName("rid"))
	regs := me.DB.Registrations(t.ID)
	reg, found := findRegistration(regs, id)
	if !found {
		http.NotFound(w, r)
		return
	}
	d, _ := findDivision(me.regDivisions(t, regs), reg.DivisionID)
	where := t.Name + ", " + d.Division.Name
	done := ""
	switch r.FormValue("action") {
	case "approve":
		if d.TeamCap > 0 && d.Teams >= d.TeamCap {
			me.renderError(w, r, http.StatusConflict, "Division is full", fmt.Sprintf("%s already has %d of %d teams. Raise its team limit to approve another.", d.Division.Name, d.Teams, d.TeamCap))
			return
		}
		teamID, err := me.DB.ApproveRegistration(id)
		if errors.Is(err, mydb.ErrRegistrationDecided) {
			me.renderError(w, r, http.StatusConflict, "Nothing changed", "This registration was already decided.")
			return
		}
		if err != nil {
			me.renderError(w, r, http.StatusInternalServerError, "Not approved", "The team could not be created. Please try again.")
			return
		}
		logLateTeam(t, userFromContext(r.Context()), reg.TeamName)
		done = "norole"
		for _, role := range me.DB.GetRolesForUser(reg.UserID) {
			if role.TeamID == teamID && role.Role == "coach" {
				done = "approved"
			}
		}
		me.notifyUser(reg.UserID, "Your team is in", reg.TeamName+" was approved for "+where+".", fmt.Sprintf("/tournaments/%d/teams/%d", t.ID, teamID))
	case "decline":
		if !me.DB.CloseRegistration(id, mydb.RegDeclined) {
			me.renderError(w, r, http.StatusConflict, "Nothing changed", "This registration was already decided.")
			return
		}
		done = "declined"
		me.notifyUser(reg.UserID, "Registration declined", reg.TeamName+" was not accepted for "+where+". Contact the tournament director with any questions.", fmt.Sprintf("/tournaments/%d/register", t.ID))
	case "paid", "unpaid":
		me.DB.SetRegistrationPaid(id, r.FormValue("action") == "paid")
	default:
		http.Error(w, "Unknown action", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/registration?done=%s", t.ID, done), http.StatusSeeOther)
}

// hasRegistrations blocks deleting a division that still holds registrations (and their waivers).
func (me *Env) hasRegistrations(tournamentID, divisionID int) bool {
	for _, r := range me.DB.Registrations(tournamentID) {
		if r.DivisionID == divisionID {
			return true
		}
	}
	return false
}

const (
	maxImportBytes = 1 << 20
	maxImportRows  = 500
)

type importRow struct{ Division, Team, Coach string }

// parseTeamCSV reads a file with a header row naming division, team and (optionally) coach columns.
func parseTeamCSV(src io.Reader) (rows []importRow, problems []string) {
	cr := csv.NewReader(src)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	head, err := cr.Read()
	if err != nil {
		return nil, []string{"The file is empty or isn't a CSV file."}
	}
	col := map[string]int{}
	for i, h := range head {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		switch h {
		case "division", "level", "age group":
			col["division"] = i
		case "team", "team name", "name":
			col["team"] = i
		case "coach", "coach name", "head coach":
			col["coach"] = i
		}
	}
	for _, need := range []string{"division", "team"} {
		if _, ok := col[need]; !ok {
			problems = append(problems, fmt.Sprintf("The first row must include a %q column.", need))
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return rows, problems
		}
		if err != nil {
			return nil, append(problems, "The file could not be read: "+err.Error()+".")
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return clip(strings.Join(strings.Fields(rec[i]), " "), 80)
			}
			return ""
		}
		row := importRow{get("division"), get("team"), get("coach")}
		if row == (importRow{}) {
			continue
		}
		line, _ := cr.FieldPos(0)
		if row.Division == "" || row.Team == "" {
			problems = append(problems, fmt.Sprintf("Line %d needs both a division and a team name.", line))
		}
		if rows = append(rows, row); len(rows) > maxImportRows {
			return nil, []string{fmt.Sprintf("Import at most %d teams at a time.", maxImportRows)}
		}
	}
}

type importTeamsData struct {
	baseData
	Problems []string
	Notice   string
	Create   bool
}

// ManageImportTeams adds teams from a CSV file. Any problem stops the whole import.
func (me *Env) ManageImportTeams(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	data := importTeamsData{baseData: newBaseWithTournament(r, t)}
	if r.Method != http.MethodPost {
		if n, err := strconv.Atoi(r.URL.Query().Get("added")); err == nil {
			skipped, _ := strconv.Atoi(r.URL.Query().Get("skipped"))
			data.Notice = fmt.Sprintf("%d team%s added.", n, plural(n))
			if skipped > 0 {
				data.Notice += fmt.Sprintf(" %d skipped because the division already had them.", skipped)
			}
		}
		me.render(w, "importTeams", data)
		return
	}
	fail := func(problems ...string) {
		data.Problems = problems
		w.WriteHeader(http.StatusBadRequest)
		me.render(w, "importTeams", data)
	}
	if blocked, msg := me.teamAddBlocked(t, userFromContext(r.Context()), false); blocked {
		fail(msg)
		return
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		fail("Choose a CSV file.")
		return
	}
	defer file.Close()
	if head.Size > maxImportBytes {
		fail("The file must be 1 MB or smaller.")
		return
	}
	data.Create = r.FormValue("create") != ""
	rows, problems := parseTeamCSV(file)

	me.regMu.Lock()
	defer me.regMu.Unlock()
	divID := map[string]int{}
	have := map[string]bool{}
	key := func(div, team string) string { return strings.ToLower(div) + "\x00" + strings.ToLower(team) }
	for _, d := range me.DB.ReturnDivisions(t.ID) {
		divID[strings.ToLower(d.Name)] = d.ID
		for _, tm := range me.DB.ReturnTeamsByDivisionID(d.ID) {
			have[key(d.Name, tm.Name)] = true
		}
	}
	if !data.Create {
		told := map[string]bool{}
		for _, row := range rows {
			d := strings.ToLower(row.Division)
			if d != "" && divID[d] == 0 && !told[d] {
				told[d] = true
				problems = append(problems, fmt.Sprintf("There is no division named %q. Create it first, or tick the box to create missing divisions.", row.Division))
			}
		}
	}
	if len(problems) == 0 && len(rows) == 0 {
		problems = []string{"The file has no teams."}
	}
	if len(problems) > 0 {
		fail(problems...)
		return
	}
	added, skipped := 0, 0
	for _, row := range rows {
		k := key(row.Division, row.Team)
		if have[k] {
			skipped++
			continue
		}
		have[k] = true
		d := strings.ToLower(row.Division)
		if divID[d] == 0 {
			id := me.DB.AddDivision(t.ID, row.Division)
			if id == 0 {
				fail(fmt.Sprintf("Division %q could not be created. %d teams were added before that.", row.Division, added))
				return
			}
			if len(t.DefaultRankingCriteria) > 0 {
				me.DB.UpdateDivision(id, row.Division, t.DefaultRankingCriteria)
			}
			divID[d] = id
		}
		me.DB.AddTeam(t.ID, divID[d], row.Team, row.Coach)
		added++
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/import-teams?added=%d&skipped=%d", t.ID, added, skipped), http.StatusSeeOther)
}
