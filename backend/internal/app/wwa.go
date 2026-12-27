package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type snapshot struct {
	UID      string
	Tail     string
	Revision int64
	Status   string
	At       time.Time
	Energy   *observation
	Events   []event
}
type observation struct {
	At        time.Time
	Remaining *int
	Crystal   *int
	Source    string
}
type event struct {
	At                                time.Time
	Kind, Name                        string
	Cost                              int
	Left                              *int
	Full                              *bool
	Targets, Cleared, Pending, Locked []string
}
type report struct {
	Done           map[string]bool
	Spent          int
	Claims         map[string]int
	Costs          map[string]int
	Cleared        map[string]bool
	Left           *int
	Wins, Failures int
	Status         string
	Details        []event
	latest, boss   time.Time
}

var runPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")
var tailPattern = regexp.MustCompile("^[a-zA-Z0-9]{4}$")

func (s snapshot) valid(now time.Time) bool {
	if s.Revision < 1 || s.At.IsZero() || s.At.After(now.Add(time.Minute)) || s.UID == "" && s.Tail == "" || s.Tail != "" && !tailPattern.MatchString(s.Tail) || strings.TrimSpace(s.UID) != s.UID {
		return false
	}
	switch s.Status {
	case "started", "running", "completed", "stopped", "kicked", "login_timeout", "crashed", "window_lost", "process_exit", "failed":
	default:
		return false
	}
	if e := s.Energy; e != nil {
		if e.Remaining == nil || *e.Remaining < 0 || *e.Remaining > 240 || e.At.IsZero() || e.At.After(s.At) || e.Source != "measured" && e.Source != "estimated" || e.Crystal != nil && (*e.Crystal < 0 || *e.Crystal > 480) {
			return false
		}
	}
	for _, e := range s.Events {
		if e.At.IsZero() || e.At.After(s.At) || e.Cost < 0 || e.Cost > 100000 {
			return false
		}
		switch e.Kind {
		case "boss", "tacet", "forgery", "training", "enemy":
			if strings.TrimSpace(e.Name) == "" {
				return false
			}
		case "boss_left":
			if e.Left == nil || *e.Left < 0 || *e.Left > 3 {
				return false
			}
		case "settlement":
			for _, list := range [][]string{e.Targets, e.Cleared, e.Pending, e.Locked} {
				for _, v := range list {
					if strings.TrimSpace(v) == "" {
						return false
					}
				}
			}
		case "tour_win", "tour_fail", "tour", "daily_task", "weekly_synthesis", "daily_small_run":
		default:
			return false
		}
	}
	return true
}
func (a *App) syncRun(w http.ResponseWriter, r *http.Request) {
	var s snapshot
	id := r.PathValue("run")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if !runPattern.MatchString(id) || dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || !s.valid(a.now()) {
		writeError(w, 400, "invalid_snapshot")
		return
	}
	ctx, cancel := a.withTimeout(r)
	defer cancel()
	fail := func(err error) { log.Print("wwa: ", err); writeError(w, 500, "database_error") }
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT account_id,id,abbr,nickname,phone_number,remark,tacet,full_waveplate_at,full_waveplate_crystal,is_active,created_at,updated_at FROM accounts WHERE ($1<>'' AND id=$1) OR ($2<>'' AND right(trim(phone_number),4)=$2) ORDER BY account_id FOR UPDATE`, s.UID, s.Tail)
	if err != nil {
		fail(err)
		return
	}
	var account Account
	count := 0
	found := false
	for rows.Next() {
		c, err := scanAccount(rows)
		if err != nil {
			rows.Close()
			fail(err)
			return
		}
		found = true
		if s.UID != "" && c.ID != s.UID || s.Tail != "" && !strings.HasSuffix(strings.TrimSpace(c.PhoneNumber.String), s.Tail) {
			continue
		}
		count++
		account = c
	}
	rows.Close()
	if rows.Err() != nil {
		fail(rows.Err())
		return
	}
	if !found {
		writeError(w, 404, "account_not_found")
		return
	}
	if count == 0 {
		writeError(w, 409, "identity_conflict")
		return
	}
	if count > 1 {
		writeError(w, 409, "ambiguous_tail")
		return
	}
	if !account.IsActive {
		writeError(w, 409, "inactive")
		return
	}
	key := account.AccountID
	first, last := a.resetDay(s.At), a.resetDay(s.At)
	for _, e := range s.Events {
		day := a.resetDay(e.At)
		if day.Before(first) {
			first = day
		}
		if day.After(last) {
			last = day
		}
	}
	data, err := json.Marshal(s)
	if err != nil {
		fail(err)
		return
	}
	var rev int64
	err = tx.QueryRowContext(ctx, `INSERT INTO wwa_runs VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(run_id) DO UPDATE SET revision=excluded.revision,snapshot=excluded.snapshot,first_day=excluded.first_day,last_day=excluded.last_day WHERE wwa_runs.account_id=$2 AND wwa_runs.revision<$3 RETURNING revision`, id, key, s.Revision, data, first.Format(time.DateOnly), last.Format(time.DateOnly)).Scan(&rev)
	reason := "unknown"
	accepted := err == nil
	if err == sql.ErrNoRows {
		var owner int
		err = tx.QueryRowContext(ctx, "SELECT account_id,revision FROM wwa_runs WHERE run_id=$1", id).Scan(&owner, &rev)
		if err == nil && owner != key {
			writeError(w, 409, "run_conflict")
			return
		}
		reason = "duplicate"
		if rev > s.Revision {
			reason = "older_revision"
		}
	}
	if err != nil {
		fail(err)
		return
	}
	if e := s.Energy; accepted && e != nil {
		var at sql.NullTime
		var source string
		err = tx.QueryRowContext(ctx, "SELECT energy_at,energy_source FROM accounts WHERE account_id=$1", key).Scan(&at, &source)
		if err != nil {
			fail(err)
			return
		}
		observed := e.At.Truncate(time.Microsecond)
		reason = "stale"
		if !at.Valid || observed.After(at.Time) || observed.Equal(at.Time) && source == "estimated" && e.Source == "measured" {
			_, cr := currentResourcesFromFullTime(account.FullWaveplateAt, account.FullWaveplateCrystal, observed)
			if e.Crystal != nil {
				cr = *e.Crystal
			}
			account.FullWaveplateAt, account.FullWaveplateCrystal = fullTimeFromCurrentResources(*e.Remaining, cr, observed)
			_, err = tx.ExecContext(ctx, `UPDATE accounts SET full_waveplate_at=$2,full_waveplate_crystal=$3,energy_at=$4,energy_source=$5,updated_at=now() WHERE account_id=$1`, key, account.FullWaveplateAt, account.FullWaveplateCrystal, observed, e.Source)
			if err != nil {
				fail(err)
				return
			}
			reason = "applied"
		}
	}
	if err = tx.Commit(); err != nil {
		fail(err)
		return
	}
	if accepted {
		a.bumpEnergyRevision()
	}
	writeJSON(w, 200, map[string]any{"account_id": key, "abbr": account.Abbr, "run_id": id, "revision": rev, "accepted": accepted, "energy_applied": reason == "applied", "reason": reason, "energy": a.energyPayload(account, a.now())})
}
func (a *App) reports(ctx context.Context, today time.Time) (map[int]report, error) {
	week := mondayOfWeek(today)
	rows, err := a.db.QueryContext(ctx, "SELECT account_id,snapshot FROM wwa_runs WHERE last_day >= $1 AND first_day <= $2 ORDER BY run_id", week.Format(time.DateOnly), today.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]report{}
	targets := map[int]map[string]bool{}
	for rows.Next() {
		var key int
		var raw []byte
		var s snapshot
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		v := out[key]
		if v.Done == nil {
			v = report{Done: map[string]bool{}, Claims: map[string]int{}, Costs: map[string]int{}, Cleared: map[string]bool{}}
			targets[key] = map[string]bool{}
		}
		if s.At.After(v.latest) {
			v.latest = s.At
			v.Status = s.Status
		}
		for _, e := range s.Events {
			day := a.resetDay(e.At)
			if day.Before(week) || day.After(today) {
				continue
			}
			if e.Kind == "boss_left" && e.At.After(v.boss) {
				v.boss = e.At
				v.Left = e.Left
			}
			if e.Kind == "weekly_synthesis" {
				v.Done[e.Kind] = true
			}
			if strings.HasPrefix(e.Kind, "tour") {
				if e.Full != nil && *e.Full {
					v.Done["weekly_door"] = true
				}
				if e.Kind == "tour_win" {
					v.Wins++
				}
				if e.Kind == "tour_fail" {
					v.Failures++
				}
			}
			if !day.Equal(today) {
				continue
			}
			v.Details = append(v.Details, e)
			switch e.Kind {
			case "daily_task", "daily_small_run":
				v.Done[e.Kind] = true
			case "settlement":
				for _, name := range e.Targets {
					targets[key][name] = true
				}
				for _, name := range e.Cleared {
					v.Cleared[name] = true
				}
			case "boss", "tacet", "forgery", "training", "enemy":
				label := e.Kind + "/" + e.Name
				v.Claims[label]++
				v.Costs[label] += e.Cost
				v.Spent += e.Cost
			}
		}
		out[key] = v
	}
	for key, v := range out {
		if v.Left != nil && *v.Left == 0 {
			v.Done["weekly_boss"] = true
		}
		complete := len(targets[key]) > 0
		for target := range targets[key] {
			complete = complete && v.Cleared[target]
		}
		if complete {
			v.Done["daily_nest"] = true
		}
	}
	return out, rows.Err()
}
