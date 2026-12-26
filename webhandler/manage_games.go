package webhandler

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

func (me *Env) ManageCreateGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(ps.ByName("did"))
	if err != nil {
		http.Error(w, "Bad division ID", http.StatusBadRequest)
		return
	}
	div := me.DB.ReturnDivisionByID(did)
	if div.ID == 0 || div.TournamentID != t.ID {
		http.Error(w, "Division not found", http.StatusNotFound)
		return
	}
	me.render(w, "manageCreateGame", manageCreateGameData{
		baseData:      newBaseWithTournament(r, t),
		DivisionID:    did,
		Division:      div,
		Teams:         me.DB.ReturnTeamsByDivisionID(did),
		Games:         me.DB.AllGamesByDivision(did),
		Locations:     me.locationsForTournament(t.ID),
		DisableDelete: me.DisableDelete,
		Ump:           me.slotBlock(t, did, nil),
		Roles:         me.roleSlotBlock(t, did, nil),
	})
}

func (me *Env) ManageCreateGameSubmit(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(r.FormValue("divisionid"))
	if err != nil {
		http.Error(w, "Bad DivisionID", http.StatusBadRequest)
		return
	}
	hid, err := strconv.Atoi(r.FormValue("hometeam"))
	if err != nil {
		http.Error(w, "Bad Home team ID", http.StatusBadRequest)
		return
	}
	aid, err := strconv.Atoi(r.FormValue("awayteam"))
	if err != nil {
		http.Error(w, "Bad Away team ID", http.StatusBadRequest)
		return
	}
	if aid == hid {
		http.Error(w, "Must select a different team as an opponent.", http.StatusBadRequest)
		return
	}
	div := me.DB.ReturnDivisionByID(did)
	if div.ID == 0 || div.TournamentID != t.ID {
		http.Error(w, "Division does not belong to this tournament", http.StatusBadRequest)
		return
	}
	homeTeam := me.DB.ReturnTeamByID(hid)
	if homeTeam.ID == 0 || homeTeam.TournamentID != t.ID {
		http.Error(w, "Home team does not belong to this tournament", http.StatusBadRequest)
		return
	}
	awayTeam := me.DB.ReturnTeamByID(aid)
	if awayTeam.ID == 0 || awayTeam.TournamentID != t.ID {
		http.Error(w, "Away team does not belong to this tournament", http.StatusBadRequest)
		return
	}
	startTime, _ := time.ParseInLocation("2006-01-02T15:04", r.FormValue("datetime"), time.Local)
	choices := parseSlotChoices(r, me.slotCount(did, 0))
	if msg := me.validateSlotsFor(t, choices, startTime, 0); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	roleChoices := me.parseRoleChoices(r, did, 0)
	if msg := me.validateRoleChoices(t, roleChoices, choices, startTime, 0); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if me.warnConflicts(w, r, t, mydb.Game{}, did, hid, aid, r.FormValue("location"), startTime) {
		return
	}
	newID := me.DB.AddGame(t.ID, did, hid, aid, r.FormValue("location"), startTime, "")
	created := me.DB.ReturnGameByID(newID)
	me.clearRoleChoices(created, roleChoices)
	if msg := me.applySlots(created, choices); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if msg := me.applyRoleChoices(created, roleChoices); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions/%d/games/new", t.ID, did), http.StatusSeeOther)
}

func (me *Env) ManageEditGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		http.Error(w, "Bad Game ID", http.StatusBadRequest)
		return
	}
	game := me.DB.ReturnGameByID(gid)
	if game.ID == 0 || game.TournamentID != t.ID {
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost {
		did, err := strconv.Atoi(r.FormValue("divisionid"))
		if err != nil {
			http.Error(w, "Bad Division ID", http.StatusBadRequest)
			return
		}
		hid, err := strconv.Atoi(r.FormValue("hometeam"))
		if err != nil {
			http.Error(w, "Bad Home Team ID", http.StatusBadRequest)
			return
		}
		aid, err := strconv.Atoi(r.FormValue("awayteam"))
		if err != nil {
			http.Error(w, "Bad Away Team ID", http.StatusBadRequest)
			return
		}
		if hid == aid {
			http.Error(w, "Home and away team must be different", http.StatusBadRequest)
			return
		}
		div := me.DB.ReturnDivisionByID(did)
		if div.ID == 0 || div.TournamentID != t.ID {
			http.Error(w, "Division does not belong to this tournament", http.StatusBadRequest)
			return
		}
		homeTeam := me.DB.ReturnTeamByID(hid)
		if homeTeam.ID == 0 || homeTeam.TournamentID != t.ID {
			http.Error(w, "Home team does not belong to this tournament", http.StatusBadRequest)
			return
		}
		awayTeam := me.DB.ReturnTeamByID(aid)
		if awayTeam.ID == 0 || awayTeam.TournamentID != t.ID {
			http.Error(w, "Away team does not belong to this tournament", http.StatusBadRequest)
			return
		}
		startTime, _ := time.ParseInLocation("2006-01-02T15:04", r.FormValue("datetime"), time.Local)
		choices := parseSlotChoices(r, me.slotCount(did, gid))
		if msg := me.validateSlotsFor(t, choices, startTime, gid); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		roleChoices := me.parseRoleChoices(r, did, gid)
		if msg := me.validateRoleChoices(t, roleChoices, choices, startTime, gid); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		if me.warnConflicts(w, r, t, game, did, hid, aid, r.FormValue("location"), startTime) {
			return
		}
		me.DB.UpdateGame(gid, did, hid, aid, r.FormValue("location"), startTime, game.Umpire)
		updated := me.DB.ReturnGameByID(gid)
		me.notifyGameChanged(game, updated)
		me.notifyLeagueReschedule(game, updated, userFromContext(r.Context()).ID)
		me.clearRoleChoices(updated, roleChoices) // free role slots first so a holder can move to an umpire slot
		if msg := me.applySlots(updated, choices); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		if msg := me.applyRoleChoices(updated, roleChoices); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions", t.ID), http.StatusSeeOther)
		return
	}
	me.render(w, "manageEditGame", manageEditGameData{
		baseData:  newBaseWithTournament(r, t),
		Game:      game,
		Teams:     me.DB.ReturnTeamsByTournamentID(t.ID),
		Divisions: me.DB.ReturnDivisions(t.ID),
		Locations: me.locationsForTournament(t.ID),
		Ump:       me.slotBlock(t, game.Division.ID, &game),
		Roles:     me.roleSlotBlock(t, game.Division.ID, &game),
	})
}

func (me *Env) ManageDeleteGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		http.Error(w, "Bad Game ID", http.StatusBadRequest)
		return
	}
	game := me.DB.ReturnGameByID(gid)
	if game.ID == 0 || game.TournamentID != t.ID {
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	if !me.DisableDelete {
		me.notifyGameDeleted(game)
		me.DB.DelGame(gid)
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions", t.ID), http.StatusSeeOther)
}
