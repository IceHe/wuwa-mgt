package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestWWASync(t *testing.T) {
	dsn := os.Getenv("WWA_EMPTY_TEST_DB")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	a, err := New(Config{DatabaseURL: dsn, Location: loc, ResetHour: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	_, err = a.db.Exec("INSERT INTO accounts(id,abbr,phone_number,is_active) VALUES ('123','a','mail00Ab',true),('456','b','other00Ab',true),('789','c','0001',false)")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerRoutes(mux)
	now := a.now().Add(-time.Minute)
	s := snapshot{Tail: "00Ab", At: now, Status: "started", Revision: 1}
	send := func(id string, code int, reason string) {
		data, _ := json.Marshal(s)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PUT", "/v1/wwa/daily-runs/"+id, bytes.NewReader(data)))
		if w.Code != code || !bytes.Contains(w.Body.Bytes(), []byte(reason)) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	send("a", 409, "ambiguous_tail")
	s.UID = "789"
	send("a", 409, "identity_conflict")
	s.Tail = ""
	send("a", 409, "inactive")
	s.UID = "123"
	s.Tail = "00Ab"
	send("a", 200, "unknown")
	zero, cr := 0, 42
	s.Revision = 2
	s.Status = "kicked"
	s.Energy = &observation{now, &zero, &cr, "estimated"}
	s.Events = []event{{At: now, Kind: "tacet", Name: "A", Cost: 60}, {At: now, Kind: "settlement", Targets: []string{"x", "y"}, Cleared: []string{"x"}}}
	send("a", 200, "applied")
	send("a", 200, "duplicate")
	s.Revision = 1
	send("a", 200, "older_revision")
	s.Revision = 3
	s.Energy.Source = "measured"
	s.Energy.Crystal = nil
	send("a", 200, "applied")
	c, err := a.fetchAccountByID(context.Background(), "123")
	if err != nil || c.FullWaveplateCrystal != 42 || a.energyPayload(c, a.now()).CurrentWaveplate != 0 {
		t.Fatal(c, err)
	}
	a.setEnergy(httptest.NewRecorder(), httptest.NewRequest("PUT", "/", bytes.NewBufferString(`{"current_waveplate":77}`)), c)
	s.Energy.At = now.Add(time.Second)
	s.At = s.Energy.At
	s.Events[1].Cleared = []string{"x", "y"}
	send("b", 200, "stale")
	s.Energy = nil
	s.Revision++
	send("b", 200, "unknown")
	for _, path := range []string{"/accounts", "/dashboard/accounts"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"Spent":120`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"daily_nest":true`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"kicked"`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"current_waveplate":77`)) {
			t.Fatal(w.Body.String())
		}
	}
	monday := time.Date(2025, 1, 6, 4, 0, 0, 0, loc)
	s.At = monday
	s.Events = []event{{At: monday.Add(-time.Second), Kind: "boss", Name: "B", Cost: 60}, {At: monday, Kind: "training", Name: "C", Cost: 40}, {At: monday.Add(-time.Second), Kind: "tour_win", Full: new(bool)}}
	send("c", 200, "unknown")
	for i, want := range []int{60, 40} {
		records, err := a.reports(context.Background(), a.resetDay(monday.Add(time.Duration(i-1)*time.Second)))
		if err != nil || records[c.AccountID].Spent != want || records[c.AccountID].Wins != 1-i {
			t.Fatal(records, err)
		}
	}
}
func TestWWAAuth(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data map[string]string
		json.NewDecoder(r.Body).Decode(&data)
		switch data["token"] {
		case "expired":
			writeJSON(w, 200, map[string]string{"reason": "expired token"})
		case "denied":
			w.WriteHeader(403)
		case "ok":
			writeJSON(w, 200, map[string]bool{"valid": true})
		}
	}))
	defer auth.Close()
	a := App{cfg: Config{AuthBaseURL: auth.URL, Location: time.UTC}, httpClient: auth.Client()}
	mux := http.NewServeMux()
	a.registerRoutes(mux)
	for token, code := range map[string]int{"": 401, "expired": 401, "denied": 403, "ok": 400} {
		r := httptest.NewRequest("PUT", "/api/v1/wwa/daily-runs/test", bytes.NewBufferString("{}"))
		r.Header.Set("X-Token", token)
		w := httptest.NewRecorder()
		a.apiPrefixHandler(a.authMiddleware(mux)).ServeHTTP(w, r)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
