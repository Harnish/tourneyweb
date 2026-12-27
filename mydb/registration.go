package mydb

import (
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// RegSettings controls public team registration for one division.
type RegSettings struct {
	DivisionID int
	Open       bool
	Deadline   time.Time // last day to register, by calendar date; zero = no deadline
	TeamCap    int       // 0 = no limit
	FeeCents   int
}

// Registration statuses.
const (
	RegPending    = "pending"
	RegWaitlisted = "waitlisted"
	RegApproved   = "approved"
	RegDeclined   = "declined"
	RegWithdrawn  = "withdrawn"
)

// Registration is one team's request to join a division.
type Registration struct {
	ID, TournamentID, DivisionID, UserID int
	TeamID                               int // the created team once approved; 0 if none or since deleted
	TeamName, CoachName, Phone, Notes    string
	Status                               string
	Paid                                 bool
	WaiverName, WaiverText               string // typed signature and the exact text it was given for
	CreatedAt                            time.Time
	UserEmail                            string // joined from users
}

// Active reports whether the request still awaits a decision.
func (r Registration) Active() bool { return r.Status == RegPending || r.Status == RegWaitlisted }

// ErrRegistrationDecided means the request was already approved, declined or withdrawn.
var ErrRegistrationDecided = errors.New("this registration was already decided")

func (me *MyDB) DivisionRegistration(divisionID int) RegSettings {
	s := RegSettings{DivisionID: divisionID}
	var deadline sql.NullTime
	err := me.DB.QueryRow(`SELECT is_open, deadline, team_cap, fee_cents FROM division_registration WHERE division_id=$1`, divisionID).
		Scan(&s.Open, &deadline, &s.TeamCap, &s.FeeCents)
	if err != nil && err != sql.ErrNoRows {
		slog.Error("DivisionRegistration", "err", err)
	}
	s.Deadline = deadline.Time
	return s
}

func (me *MyDB) SetDivisionRegistration(s RegSettings) {
	var deadline any
	if !s.Deadline.IsZero() {
		deadline = s.Deadline.Format("2006-01-02")
	}
	if _, err := me.DB.Exec(`INSERT INTO division_registration (division_id, is_open, deadline, team_cap, fee_cents)
		VALUES ($1,$2,$3::date,$4,$5)
		ON CONFLICT (division_id) DO UPDATE SET is_open=$2, deadline=$3::date, team_cap=$4, fee_cents=$5`,
		s.DivisionID, s.Open, deadline, s.TeamCap, s.FeeCents); err != nil {
		slog.Error("SetDivisionRegistration", "err", err)
	}
}

// RegistrationText returns the tournament's registration instructions and waiver.
func (me *MyDB) RegistrationText(tournamentID int) (info, waiver string) {
	if err := me.DB.QueryRow(`SELECT reg_info, reg_waiver FROM tournaments WHERE id=$1`, tournamentID).Scan(&info, &waiver); err != nil {
		slog.Error("RegistrationText", "err", err)
	}
	return info, waiver
}

func (me *MyDB) SetRegistrationText(tournamentID int, info, waiver string) {
	if _, err := me.DB.Exec(`UPDATE tournaments SET reg_info=$1, reg_waiver=$2 WHERE id=$3`, info, waiver, tournamentID); err != nil {
		slog.Error("SetRegistrationText", "err", err)
	}
}

func (me *MyDB) AddRegistration(r Registration) (int, error) {
	var id int
	err := me.DB.QueryRow(`INSERT INTO registrations
		(tournament_id, division_id, user_id, team_name, coach_name, phone, notes, status, waiver_name, waiver_text)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		r.TournamentID, r.DivisionID, r.UserID, r.TeamName, r.CoachName, r.Phone, r.Notes, r.Status, r.WaiverName, r.WaiverText).Scan(&id)
	if err != nil {
		slog.Error("AddRegistration", "err", err)
	}
	return id, err
}

// Registrations lists a tournament's requests, oldest first.
func (me *MyDB) Registrations(tournamentID int) []Registration {
	rows, err := me.DB.Query(`SELECT r.id, r.tournament_id, r.division_id, r.user_id, COALESCE(r.team_id,0), r.team_name, r.coach_name,
		r.phone, r.notes, r.status, r.paid, r.waiver_name, r.waiver_text, r.created_at, u.email
		FROM registrations r JOIN users u ON u.id = r.user_id WHERE r.tournament_id=$1 ORDER BY r.id`, tournamentID)
	if err != nil {
		slog.Error("Registrations", "err", err)
		return nil
	}
	defer rows.Close()
	var out []Registration
	for rows.Next() {
		var r Registration
		if err := rows.Scan(&r.ID, &r.TournamentID, &r.DivisionID, &r.UserID, &r.TeamID, &r.TeamName, &r.CoachName,
			&r.Phone, &r.Notes, &r.Status, &r.Paid, &r.WaiverName, &r.WaiverText, &r.CreatedAt, &r.UserEmail); err != nil {
			slog.Error("Registrations scan", "err", err)
			continue
		}
		out = append(out, r)
	}
	return out
}

// ApproveRegistration creates the team and makes the registrant its coach, all or nothing.
// A role the registrant already holds in the tournament is kept (one role per person per tournament).
func (me *MyDB) ApproveRegistration(id int) (teamID int, err error) {
	tx, err := me.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var tid, userID int
	err = tx.QueryRow(`UPDATE registrations SET status='approved' WHERE id=$1 AND status IN ('pending','waitlisted') RETURNING tournament_id, user_id`, id).Scan(&tid, &userID)
	if err == sql.ErrNoRows {
		return 0, ErrRegistrationDecided
	}
	if err != nil {
		return 0, err
	}
	if err = tx.QueryRow(`INSERT INTO teams (tournament_id, division_id, name, coach)
		SELECT tournament_id, division_id, team_name, coach_name FROM registrations WHERE id=$1 RETURNING id`, id).Scan(&teamID); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`UPDATE registrations SET team_id=$1 WHERE id=$2`, teamID, id); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`INSERT INTO tournament_roles (user_id, tournament_id, role, team_id) VALUES ($1,$2,'coach',$3)
		ON CONFLICT (user_id, tournament_id) DO NOTHING`, userID, tid, teamID); err != nil {
		return 0, err
	}
	return teamID, tx.Commit()
}

// CloseRegistration declines or withdraws a request that is still waiting; false if it was already decided.
func (me *MyDB) CloseRegistration(id int, status string) bool {
	res, err := me.DB.Exec(`UPDATE registrations SET status=$1 WHERE id=$2 AND status IN ('pending','waitlisted')`, status, id)
	if err != nil {
		slog.Error("CloseRegistration", "err", err)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (me *MyDB) SetRegistrationPaid(id int, paid bool) {
	if _, err := me.DB.Exec(`UPDATE registrations SET paid=$1 WHERE id=$2`, paid, id); err != nil {
		slog.Error("SetRegistrationPaid", "err", err)
	}
}
