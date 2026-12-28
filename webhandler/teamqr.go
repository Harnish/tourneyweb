package webhandler

import (
	"fmt"
	"net/http"

	"github.com/julienschmidt/httprouter"
	qrcode "github.com/skip2/go-qrcode"
)

// TeamQRCode serves a PNG QR code encoding the team's public page URL.
func (me *Env) TeamQRCode(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, team, ok := me.teamFromRoute(w, r, ps)
	if !ok {
		return
	}

	url := fmt.Sprintf("%s/tournaments/%d/teams/%d", me.BaseURL, t.ID, team.ID)
	png, err := qrcode.Encode(url, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, "Failed to generate QR code", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

// TeamSheet renders a printable team sheet: roster plus a QR code linking to
// the team's public page.
func (me *Env) TeamSheet(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, team, ok := me.teamFromRoute(w, r, ps)
	if !ok {
		return
	}
	me.render(w, "teamSheet", teamSheetData{
		baseData: newBaseWithTournament(r, t),
		Team:     team,
		Players:  me.DB.GetPlayersByTeamID(team.ID),
	})
}
