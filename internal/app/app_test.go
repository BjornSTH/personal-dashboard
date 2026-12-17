package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgeAndProfileValidation(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	if got := AgeAt(time.Date(2000, 12, 18, 0, 0, 0, 0, time.UTC), now); got != 25 {
		t.Fatalf("age before birthday: %d", got)
	}
	if got := AgeAt(time.Date(2000, 12, 17, 0, 0, 0, 0, time.UTC), now); got != 26 {
		t.Fatalf("age on birthday: %d", got)
	}
	for _, d := range []string{"", "2025-02-29", "17-12-2000", "2027-01-01"} {
		p := Profile{BirthDate: d}
		if _, err := validateProfile(p, now); err == nil {
			t.Errorf("expected invalid date rejected: %q", d)
		}
	}
}

func TestZodiacBoundaries(t *testing.T) {
	cases := []struct{ date, want string }{{"2026-03-20", "Рыбы"}, {"2026-03-21", "Овен"}, {"2026-04-19", "Овен"}, {"2026-04-20", "Телец"}, {"2026-06-20", "Близнецы"}, {"2026-06-21", "Рак"}, {"2026-12-21", "Стрелец"}, {"2026-12-22", "Козерог"}, {"2026-01-19", "Козерог"}, {"2026-01-20", "Водолей"}}
	for _, tc := range cases {
		d, _ := ParseDate(tc.date)
		if got := Zodiac(d); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.date, got, tc.want)
		}
	}
}

func fixture(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	sourcePath := filepath.Join(dir, "sources.json")
	if err := os.WriteFile(sourcePath, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(db, sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	return s, dbPath, sourcePath
}
func call(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProfileAndHabitPersistenceAndDateScope(t *testing.T) {
	s, path, source := fixture(t)
	h := s.Handler()
	w := call(t, h, "PUT", "/api/profile", `{"displayName":"Проверка","birthDate":"2000-12-18","interests":["наука"]}`)
	if w.Code != 200 {
		t.Fatalf("profile save: %d %s", w.Code, w.Body.String())
	}
	w = call(t, h, "POST", "/api/habits", `{"title":"Читать"}`)
	var habit Habit
	if err := json.Unmarshal(w.Body.Bytes(), &habit); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		w = call(t, h, "PUT", fmt.Sprintf("/api/habits/%d/completion", habit.ID), `{"date":"2026-12-17","completed":true}`)
		if w.Code != 200 {
			t.Fatalf("completion: %d %s", w.Code, w.Body.String())
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM habit_completions WHERE habit_id=?`, habit.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate completion count %d, err %v", count, err)
	}
	s.db.Close()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s2, err := New(db, source)
	if err != nil {
		t.Fatal(err)
	}
	w = call(t, s2.Handler(), "GET", "/api/habits?date=2026-12-17", "")
	if !strings.Contains(w.Body.String(), `"completed":true`) {
		t.Fatalf("expected completed on first date: %s", w.Body.String())
	}
	w = call(t, s2.Handler(), "GET", "/api/habits?date=2026-12-18", "")
	if !strings.Contains(w.Body.String(), `"completed":false`) {
		t.Fatalf("completion leaked into another date: %s", w.Body.String())
	}
	w = call(t, s2.Handler(), "GET", "/api/profile", "")
	if !strings.Contains(w.Body.String(), "Проверка") {
		t.Fatalf("profile did not persist: %s", w.Body.String())
	}
}

func TestTarotOncePerDateAndDiceBounds(t *testing.T) {
	s, _, _ := fixture(t)
	h := s.Handler()
	body := `{"date":"2026-12-17"}`
	a := call(t, h, "POST", "/api/tarot/draw", body)
	b := call(t, h, "POST", "/api/tarot/draw", body)
	if a.Code != 200 || b.Code != 200 {
		t.Fatalf("draw statuses %d %d", a.Code, b.Code)
	}
	var first, second struct {
		Card Card `json:"card"`
	}
	_ = json.Unmarshal(a.Body.Bytes(), &first)
	_ = json.Unmarshal(b.Body.Bytes(), &second)
	if first.Card.Key == "" || first.Card.Key != second.Card.Key {
		t.Fatalf("tarot not stable: %s %s", a.Body.String(), b.Body.String())
	}
	if first.Card.Image != "/assets/tarot/"+first.Card.Key+".jpeg" || first.Card.Artist != "Pamela Colman Smith" || first.Card.SourcePage == "" || first.Card.License == "" {
		t.Fatalf("tarot image metadata missing or mismatched: %+v", first.Card)
	}
	var count int
	_ = s.db.QueryRow(`SELECT count(*) FROM tarot_draws WHERE selected_date=?`, "2026-12-17").Scan(&count)
	if count != 1 {
		t.Fatalf("tarot count=%d", count)
	}
	for i := 0; i < 100; i++ {
		w := call(t, h, "POST", "/api/dice/roll", `{"date":"2026-12-17","sides":6}`)
		var got struct {
			Result int `json:"result"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != 201 || got.Result < 1 || got.Result > 6 {
			t.Fatalf("invalid dice response %d: %s", w.Code, w.Body.String())
		}
	}
}

func TestAllTarotScansAreMappedAndServedLocally(t *testing.T) {
	s, _, _ := fixture(t)
	if len(s.tarotAssets) != 22 {
		t.Fatalf("got %d tarot image records, want 22", len(s.tarotAssets))
	}
	for _, card := range deck {
		asset, ok := s.tarotAssets[card.Key]
		if !ok || asset.LocalPath == "" {
			t.Errorf("missing local asset for %q", card.Key)
			continue
		}
		w := call(t, s.Handler(), "GET", asset.LocalPath, "")
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/jpeg") || len(w.Body.Bytes()) < 1000 {
			t.Errorf("asset %s: status=%d type=%q bytes=%d", asset.LocalPath, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
}

func TestLoadConfigUses8081AndHonorsAddressOverride(t *testing.T) {
	t.Setenv("ADDR", "")
	t.Setenv("DATABASE_PATH", "")
	t.Setenv("NEWS_SOURCES", "")
	addr, _ := LoadConfig()
	if addr != ":8081" {
		t.Fatalf("default address=%q, want :8081", addr)
	}
	t.Setenv("ADDR", "127.0.0.1:9123")
	addr, _ = LoadConfig()
	if addr != "127.0.0.1:9123" {
		t.Fatalf("address override=%q", addr)
	}
}

func TestRankingUsesRealFactorsAndReasons(t *testing.T) {
	now := time.Now()
	a := Article{Title: "Новые технологии открывают возможности", PublishedAt: now.Format(time.RFC3339), Feedback: "like"}
	scoreArticle(&a, []string{"технологии"}, now)
	if a.Score != 13 {
		t.Fatalf("score=%d reasons=%v", a.Score, a.Reasons)
	}
	if len(a.Reasons) != 4 {
		t.Fatalf("expected each factor to be explained: %v", a.Reasons)
	}
	similar := Article{Title: "Новости науки"}
	scoreArticleWithSignals(&similar, nil, map[string]int{"наука": 3}, now)
	if similar.Score != 3 || !strings.Contains(strings.Join(similar.Reasons, " "), "вашим отметкам") {
		t.Fatalf("similar-topic reaction missing: %+v", similar)
	}
	b := Article{Title: "Новости экономики"}
	scoreArticle(&b, nil, now)
	b.Feedback = "dislike"
	b.Score = 0
	b.Reasons = nil
	scoreArticle(&b, nil, now)
	if b.Score != -5 || !strings.Contains(strings.Join(b.Reasons, " "), "(-5)") {
		t.Fatalf("negative reaction not reflected: %+v", b)
	}
}

func TestResetAdaptationPreservesProfileAndRSSFailureIsolation(t *testing.T) {
	feedURL := "https://feeds.test"
	feedXML := `<rss version="2.0"><channel><item><title>Научная новость</title><link>https://example.test/article</link><description>Новости науки</description><guid>article-1</guid><pubDate>Wed, 17 Dec 2025 12:00:00 +0000</pubDate></item></channel></rss>`
	s, _, sourcePath := fixture(t)
	cfg := fmt.Sprintf(`[{"name":"OK","url":%q,"enabled":true},{"name":"Bad","url":%q,"enabled":true}]`, feedURL+"/ok", feedURL+"/bad")
	if err := os.WriteFile(sourcePath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	s.sources = nil
	if err := json.Unmarshal([]byte(cfg), &s.sources); err != nil {
		t.Fatal(err)
	}
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := 200, feedXML
		if strings.HasSuffix(r.URL.Path, "/bad") {
			status, body = 503, "offline"
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	count, issues := s.Refresh(context.Background())
	if count != 1 || len(issues) != 1 {
		t.Fatalf("partial RSS result count=%d issues=%v", count, issues)
	}
	if _, e := s.db.Exec(`UPDATE news_sources SET last_fetched_at='2026-12-16T00:00:00Z' WHERE name='Bad'`); e != nil {
		t.Fatal(e)
	}
	var newsState struct {
		Stale  bool     `json:"stale"`
		Issues []string `json:"issues"`
	}
	w := call(t, s.Handler(), "GET", "/api/news", "")
	if e := json.Unmarshal(w.Body.Bytes(), &newsState); e != nil || !newsState.Stale || len(newsState.Issues) == 0 {
		t.Fatalf("stale cached news not reported: %s (%v)", w.Body.String(), e)
	}
	call(t, s.Handler(), "PUT", "/api/profile", `{"displayName":"Сохранить","birthDate":"1990-01-01","interests":["наука"]}`)
	if _, e := s.db.Exec(`INSERT INTO news_feedback(article_id,value,updated_at) SELECT id,'like','now' FROM news_articles`); e != nil {
		t.Fatal(e)
	}
	w = call(t, s.Handler(), "POST", "/api/news/adaptation/reset", `{}`)
	if w.Code != 200 {
		t.Fatalf("reset: %d", w.Code)
	}
	var pcount, fcount int
	_ = s.db.QueryRow(`SELECT count(*) FROM profile WHERE display_name='Сохранить'`).Scan(&pcount)
	_ = s.db.QueryRow(`SELECT count(*) FROM news_feedback`).Scan(&fcount)
	if pcount != 1 || fcount != 0 {
		t.Fatalf("reset changed profile or left feedback: profile=%d feedback=%d", pcount, fcount)
	}
}

func TestNewsWithoutSourcesIsEmptyNotFake(t *testing.T) {
	s, _, _ := fixture(t)
	w := call(t, s.Handler(), "GET", "/api/news", "")
	var result struct {
		Articles []Article `json:"articles"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Articles) != 0 {
		t.Fatalf("unexpected news: %+v", result.Articles)
	}
}
