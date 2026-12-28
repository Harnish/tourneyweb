# TourneyWeb

TourneyWeb is an open-source Go web application for managing sports tournaments. Initially built for baseball, it works for any sport with scheduled games between two teams. It tracks divisions, teams, games, and standings with configurable tiebreaker rankings.

Check out [TODO.md](TODO.md) if you want to help out.

---

## Screenshots

**Tournament and league list**

![Tournament home](docs/screenshots/home.png)

**League page**

![League page](docs/screenshots/league.png)

**Division standings and games**

![Division standings](docs/screenshots/standings.png)

**Full game schedule**

![Game schedule](docs/screenshots/games.png)

---

## Features

- **Multi-tournament** — manage multiple tournaments simultaneously, each with their own divisions, teams, and schedule
- **Division standings** — automatic win/loss/runs standings with two configurable tiebreaker algorithms
- **Game scheduling** — create and edit games with location, date/time, and umpire fields
- **Conflict-aware scheduling** — build a round-robin across several fields with daily hours, game length and minimum rest; preview it (including games that do not fit) before saving. Adding or moving a game warns when its field or a team is already booked
- **Team registration** — open registration per division with a deadline, team limit and fee; coaches register from the tournament page, sign the waiver, and join a waitlist when a division is full. Approving a request creates the team and makes the registrant its coach. Fees are collected outside the app and marked paid by hand
- **CSV team import** — add many teams at once from a spreadsheet with division, team and coach columns
- **Game day** — postpone, cancel or shift one game, a field or a whole day at once; each coach, follower and assigned umpire gets a single notice listing their games. Postponed and cancelled games are marked on every schedule and free their field
- **My Teams** — logged-in users see every team they coach or follow with its next game, directions to the field and standing; each public team page shows the same
- **Calendar subscription** — `.ics` feeds per team and per tournament for Apple, Outlook and Google Calendar, including cancellations and final scores
- **Live scores** — open schedule, standings, bracket and team pages pick up new scores about once a minute
- **Printable schedule** — day by day, for everyone or one division, team or field
- **Team messages** — send a message to every coach or one division, optionally including followers and assigned crew, and post it as news
- **Score entry** — score games with 0–40 per-team run counts; standings update immediately
- **Full edit support** — edit tournaments, divisions, teams, and games after creation
- **User authentication** — email-based accounts with bcrypt passwords, email verification, and password reset flow
- **Role-based access control** — three roles per tournament: `director` (full tournament management), `staff` (score entry only), `coach` (reserved); site-wide `admin` flag for system administration
- **Invitations** — directors can invite unregistered users by email; role is applied automatically on registration
- **Score entry for staff** — staff users see a "Score" link on the public games page; directors get a full admin score view
- **Umpires** — users register as umpires on their profile (certification link + optional certificate image); directors set umpires per game by division (1–4), assign registered umpires or free-form names, and verify umpires per tournament and flag expired certifications (umpires can also set their own expiration date; expired umpires show a warning but stay assignable); assigned umpires get an email and accept/decline on their own "my games" page; overlapping assignments (2-hour window) are blocked
- **Extra game roles** — directors name roles per tournament (scorekeeper, scoreboard, safety...), set how many each level needs on the division edit page, and fill each game's slots by searching registered users or typing a name; assignees are notified and accept/decline, overlaps with umpire or other role assignments are blocked, and everyone sees their duties on the combined "My assignments" page
- **Umpire pay report** — set an optional pay per game on each division; a director report counts each umpire's assigned games by division (declined and absent-marked games excluded), shows amounts and totals, and exports CSV
- **Coach and umpire scoring** — coaches report scores for their own games (matching reports confirm; differing reports flag the game disputed and notify the assigned umpires), umpires enter the final score, and directors/staff can always overwrite; standings follow the first coach's score and brackets advance only on a confirmed or final score
- **Leagues** — create a league from the same form as a tournament (choose the type, optional end date). A league is a long-running tournament with its own "Leagues" section on the home page: the same levels, teams, games, scoring, umpire and role slots, and following. Schedule the season up front and reschedule as needed; when a published game's time or field changes, both teams' coaches and followers of either team or the level are notified (umpires and role holders still get their re-confirm notices). Teams cannot be added once the season starts (a league director or site admin can use "Add late team"). A "Create playoff tournament" button on the league's manage page copies its levels and teams, in standings order, into a new linked tournament (a draft until approved unless an admin creates it)
- **Following** — registered users follow a tournament, level or team from the tournament list (which has a name search) and from tournament, division and team pages; manage them on `/following`. A follower of a level or team gets an inbox and email alert with the final score when a game's result becomes official (coaches agree, or an umpire/director/staff enters it), and a correction alert if that score later changes. Following a tournament sends no alerts; it only lists you first in the director's slot user search along with followers of the game's level. Alert emails include a signed one-click unfollow link (signed with `csrfkey`, so rotating that key invalidates old links). A separate profile switch mutes follower alerts
- **Notifications** — every user has an in-app inbox (unread count in the nav bar) and gets an email for the same event; umpire assignment, change, cancellation, removal, decline and volunteer notices all use it
- **Score notices** — directors (or site admins when a tournament has none) are notified when a game is scored or its score is corrected; anyone can turn these off on their profile page
- **Umpire availability** — umpires see upcoming tournaments and mark themselves available (with an optional note); directors are notified and see volunteers first on the manage umpires page
- **CSRF protection** — all state-changing forms are protected with `gorilla/csrf`
- **Delete confirmation** — browser confirm dialogs guard all delete operations
- **Delete lock** — optional `disabledelete` flag prevents accidental deletions during live tournaments
- **Container-ready** — Docker image with multi-stage build, non-root user, and health check

---

## Building

```bash
go build
```

Requires Go 1.21+. All dependencies are managed with Go modules.

---

## Database Setup

TourneyWeb uses **PostgreSQL**. Tables are created automatically on first startup — you only need to provision the database and user.

Use [homelab_db_provisioner](https://github.com/Harnish/homelab_db_provisioner) to provision the database via a JSON config:

```json
{
  "servers": [
    {
      "name": "local",
      "connection": "postgres://postgres:rootpassword@localhost:5432/postgres?sslmode=disable",
      "databases": [
        {
          "database": "tourneyweb",
          "username": "tourneyweb1",
          "password": "CHANGE_ME"
        }
      ]
    }
  ]
}
```

Run the provisioner (Docker example):

```bash
docker run --rm \
  -v $(pwd)/config.json:/config/config.json \
  ghcr.io/harnish/homelab_db_provisioner
```

Or manually:

```sql
CREATE DATABASE tourneyweb;
CREATE USER tourneyweb1 WITH PASSWORD 'CHANGE_ME';
GRANT ALL PRIVILEGES ON DATABASE tourneyweb TO tourneyweb1;
-- PostgreSQL 15+: also grant schema ownership
ALTER DATABASE tourneyweb OWNER TO tourneyweb1;
```

---

## Configuration

Copy the example config and fill in your values:

```bash
cp tourneyweb.conf.example tourneyweb.conf
```

```yaml
port: 8989
debug: false
database: postgres://tourneyweb1:CHANGE_ME@localhost:5432/tourneyweb?sslmode=disable
csrfkey: CHANGE_ME_generate_with_openssl_rand_hex_32
disabledelete: false
bannerimagepath: dawgpoundlogo.jpg
```

Generate a CSRF key:

```bash
openssl rand -hex 32
```

Config is loaded from `tourneyweb.conf`, then `config.yaml`, then `/etc/go-periodical-rack/config.yaml` — first file found wins.

### Environment Variable Overrides

All config values can be overridden with environment variables (useful for containers):

| Variable | Config key |
|---|---|
| `PORT` | `port` |
| `DEBUG` | `debug` |
| `DATABASE_URL` | `database` |
| `CSRF_KEY` | `csrfkey` |
| `DISABLE_DELETE` | `disabledelete` |
| `BANNER_IMAGE_PATH` | `bannerimagepath` |
| `SMTP_HOST` | `smtphost` |
| `SMTP_PORT` | `smtpport` |
| `SMTP_USERNAME` | `smtpusername` |
| `SMTP_PASSWORD` | `smtppassword` |
| `FROM_EMAIL` | `fromemail` |
| `BASE_URL` | `baseurl` |
| `DISABLE_EMAIL_VERIFICATION` | `disableemailverification` |
| `TIMEZONE` | `timezone` |

Set `timezone` to where the games are played (for example `America/New_York`). Containers usually run in UTC, so without it "next game" can be hours off. It does not change stored or displayed game times.

---

## Running

```bash
./tourneyweb
```

The app listens on the configured port (default `8989`). All tables are created automatically if they don't exist.

---

## Docker

### Build

```bash
docker build -t tourneyweb .
```

### Run

```bash
docker run -d \
  -p 8989:8989 \
  -e DATABASE_URL="postgres://tourneyweb1:CHANGE_ME@db:5432/tourneyweb?sslmode=disable" \
  -e CSRF_KEY="$(openssl rand -hex 32)" \
  -v /path/to/banner.jpg:/app/banner.jpg \
  -e BANNER_IMAGE_PATH=/app/banner.jpg \
  tourneyweb
```

Pre-built images are published to GitHub Container Registry on every push to `master`:

```bash
docker pull ghcr.io/harnish/tourneyweb:latest
```

---

## URL Structure

### Public

| Path | Description |
|---|---|
| `/` | Tournament list |
| `/tournaments/:tid` | Tournament home / division standings |
| `/tournaments/:tid/divisions/:did` | Division standings detail |
| `/tournaments/:tid/teams/:teamid` | Team schedule and results |
| `/tournaments/:tid/games` | Full game schedule |
| `/tournaments/:tid/print` | Printable schedule; optional `division`, `team` and `field` filters |
| `/tournaments/:tid/calendar.ics` | Tournament calendar feed |
| `/tournaments/:tid/teams/:teamid/calendar.ics` | Team calendar feed |
| `/tournaments/:tid/live` | Short text that changes when games or scores do (polled by open pages) |

### Auth

| Path | Description |
|---|---|
| `/login` | Sign in |
| `/register` | Create account |
| `/verify` | Email verification (link from email) |
| `/resend-verification` | Resend verification email |
| `/password-reset` | Request password reset |
| `/password-reset/confirm` | Set new password (link from email) |

### Profile and umpires (logged in)

| Path | Description |
|---|---|
| `/profile` | Edit profile; mark yourself an umpire, add certification link/image |
| `/umpire` | My assignments (umpire games and extra roles) with accept/decline; upcoming tournaments with Available / Withdraw |
| `/my-teams` | Teams I coach or follow: next game, directions, standing |
| `/following` | Tournaments, levels and teams I follow, with Unfollow |
| `/notifications` | My notifications; opening one marks it read and follows its link |
| `/umpires/:uid/certificate` | Certificate image (owner, admins, directors of published tournaments) |

### Score entry (coaches, umpires)

| Path | Description |
|---|---|
| `/tournaments/:tid/coach/games/:gid/score` | Coach reports or confirms the score for their team's game |
| `/tournaments/:tid/umpire/games/:gid/score` | Assigned umpire enters the final score |

### Score entry (directors + staff)

| Path | Description |
|---|---|
| `/tournaments/:tid/score/games/:gid` | Enter score for a game |

### Director management (directors + admins)

| Path | Description |
|---|---|
| `/tournaments/:tid/manage/roles` | View/assign/remove roles, invite users |
| `/tournaments/:tid/manage/registration` | Registration settings, approvals, waitlist and payment marks |
| `/tournaments/:tid/manage/import-teams` | Import teams from a CSV file |
| `/tournaments/:tid/manage/umpire-pay` | Umpire pay report (games by division, amounts, mark absent); `.csv` suffix downloads it |
| `/tournaments/:tid/manage/umpires` | List registered umpires, verify/unverify for this tournament (published tournaments only) |

### Admin (requires `is_admin`)

| Path | Description |
|---|---|
| `/admin/tournaments` | List / create tournaments |
| `/admin/tournaments/:tid` | Tournament overview |
| `/admin/tournaments/:tid/edit` | Edit tournament |
| `/admin/tournaments/:tid/divisions` | Add division |
| `/admin/tournaments/:tid/divisions/:did` | Division admin view |
| `/admin/tournaments/:tid/divisions/:did/edit` | Edit division |
| `/admin/tournaments/:tid/teams` | Add / list teams |
| `/admin/tournaments/:tid/teams/:teamid/edit` | Edit team |
| `/admin/tournaments/:tid/games` | Game list with score / edit / delete |
| `/admin/tournaments/:tid/divisions/:did/games/new` | Create game |
| `/admin/tournaments/:tid/games/:gid/score` | Enter score |
| `/admin/tournaments/:tid/games/:gid/edit` | Edit game |

---

## Standings / Rankings

Two tiebreaker algorithms are available. Both sort by wins first, then apply different secondary criteria:

- `WinsRunsAgainstRunsEarnedHead2Head` — fewest runs allowed, then most runs scored, then head-to-head
- `WinsHead2HeadRunsAgainstRunsEarned` — head-to-head first, then fewest runs allowed, then most runs scored

The algorithm is selected per-call in the handler. A configurable per-division algorithm is on the roadmap (see TODO.md).

---

## Development Notes

- No ORM — direct SQL via `jackc/pgx/v5/stdlib` using `database/sql`
- HTML rendering uses `html/template` with layouts in `webhandler/templates/`
- All admin routes share the `RequestLogger` middleware which enforces session auth
- The `DisableDelete` flag is checked in handlers before any delete operation
- `ScoreGame` writes to both `games` (final score columns) and `games_by_team` (one row per team per game, used for standings); `UpdateGame` re-syncs `games_by_team` if the game is already scored
