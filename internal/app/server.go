package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	webassets "personal-dashboard/web"
)

type Server struct {
	db          *sql.DB
	mux         *http.ServeMux
	sources     []Source
	client      *http.Client
	lastRefresh time.Time
	refreshMu   chan struct{}
	tarotAssets map[string]tarotAsset
}
type tarotAsset struct {
	Key         string `json:"key"`
	Filename    string `json:"filename"`
	LocalPath   string `json:"localPath"`
	Artist      string `json:"artist"`
	Edition     string `json:"edition"`
	SourcePage  string `json:"sourcePage"`
	OriginalURL string `json:"originalURL"`
	License     string `json:"license"`
}
type Source struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type errBody struct {
	Error APIError `json:"error"`
}

func New(db *sql.DB, sourceFile string) (*Server, error) {
	s := &Server{db: db, mux: http.NewServeMux(), client: &http.Client{Timeout: 12 * time.Second}, refreshMu: make(chan struct{}, 1)}
	b, err := os.ReadFile(sourceFile)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &s.sources); err != nil {
		return nil, err
	}
	assetData, err := webassets.Files.ReadFile("assets/tarot/metadata.json")
	if err != nil {
		return nil, fmt.Errorf("load tarot metadata: %w", err)
	}
	var tarotList []tarotAsset
	if err = json.Unmarshal(assetData, &tarotList); err != nil {
		return nil, fmt.Errorf("decode tarot metadata: %w", err)
	}
	s.tarotAssets = make(map[string]tarotAsset, len(tarotList))
	for _, asset := range tarotList {
		if asset.Key == "" || asset.LocalPath == "" || asset.SourcePage == "" || asset.License == "" {
			return nil, fmt.Errorf("incomplete tarot metadata for %q", asset.Key)
		}
		s.tarotAssets[asset.Key] = asset
	}
	if len(s.tarotAssets) != len(deck) {
		return nil, fmt.Errorf("tarot assets: expected %d unique cards, got %d", len(deck), len(s.tarotAssets))
	}
	for _, card := range deck {
		asset, ok := s.tarotAssets[card.Key]
		if !ok || !strings.HasPrefix(asset.LocalPath, "/assets/tarot/") || filepath.Base(asset.LocalPath) != asset.Filename {
			return nil, fmt.Errorf("missing or invalid local tarot asset for %q", card.Key)
		}
		if _, err = webassets.Files.ReadFile("assets/tarot/" + asset.Filename); err != nil {
			return nil, fmt.Errorf("read tarot image %q: %w", card.Key, err)
		}
	}
	staticFS, err := fs.Sub(webassets.Files, "static")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	assetFS, err := fs.Sub(webassets.Files, "assets")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetFS))))
	s.mux.HandleFunc("GET /", s.home)
	s.mux.HandleFunc("GET /api/health", s.health)
	s.mux.HandleFunc("GET /api/profile", s.getProfile)
	s.mux.HandleFunc("PUT /api/profile", s.putProfile)
	s.mux.HandleFunc("GET /api/habits", s.getHabits)
	s.mux.HandleFunc("POST /api/habits", s.createHabit)
	s.mux.HandleFunc("PATCH /api/habits/{id}", s.patchHabit)
	s.mux.HandleFunc("DELETE /api/habits/{id}", s.archiveHabit)
	s.mux.HandleFunc("PUT /api/habits/{id}/completion", s.completion)
	s.mux.HandleFunc("GET /api/habits/{id}/history", s.history)
	s.mux.HandleFunc("GET /api/daily-content", s.daily)
	s.mux.HandleFunc("GET /api/tarot", s.getTarot)
	s.mux.HandleFunc("POST /api/tarot/draw", s.drawTarot)
	s.mux.HandleFunc("POST /api/dice/roll", s.rollDice)
	s.mux.HandleFunc("GET /api/dice/history", s.diceHistory)
	s.mux.HandleFunc("GET /api/news", s.news)
	s.mux.HandleFunc("POST /api/news/refresh", s.refresh)
	s.mux.HandleFunc("PUT /api/news/{id}/feedback", s.putFeedback)
	s.mux.HandleFunc("DELETE /api/news/{id}/feedback", s.deleteFeedback)
	s.mux.HandleFunc("POST /api/news/adaptation/reset", s.resetAdaptation)
	return s, nil
}
func (s *Server) Handler() http.Handler { return s.security(s.mux) }
func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	t, e := template.ParseFS(webassets.Files, "templates/index.html")
	if e != nil {
		http.Error(w, "Template unavailable", 500)
		return
	}
	if e = t.Execute(w, nil); e != nil {
		log.Printf("template: %v", e)
	}
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code, msg string) {
	if status >= 500 {
		log.Printf("api error code=%s: %s", code, msg)
	}
	writeJSON(w, status, errBody{APIError{code, msg}})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		fail(w, 400, "INVALID_JSON", "Некорректные данные запроса")
		return false
	}
	if d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "INVALID_JSON", "В запросе должно быть одно значение JSON")
		return false
	}
	return true
}
func dateParam(r *http.Request, key string, def time.Time) (string, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def.Format("2006-01-02"), nil
	}
	if _, e := ParseDate(v); e != nil {
		return "", ErrValidation
	}
	return v, nil
}
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, c := context.WithTimeout(r.Context(), 2*time.Second)
	defer c()
	if e := s.db.PingContext(ctx); e != nil {
		fail(w, 503, "DB_UNAVAILABLE", "База данных недоступна")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	var p Profile
	var raw string
	e := s.db.QueryRowContext(r.Context(), `SELECT display_name,birth_date,interests_json FROM profile WHERE id=1`).Scan(&p.DisplayName, &p.BirthDate, &raw)
	if errors.Is(e, sql.ErrNoRows) {
		writeJSON(w, 200, Profile{Interests: []string{}})
		return
	}
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить профиль")
		return
	}
	_ = json.Unmarshal([]byte(raw), &p.Interests)
	b, _ := ParseDate(p.BirthDate)
	p.Age = AgeAt(b, time.Now())
	p.Zodiac = Zodiac(b)
	p.Exists = true
	writeJSON(w, 200, p)
}
func (s *Server) putProfile(w http.ResponseWriter, r *http.Request) {
	var p Profile
	if !decode(w, r, &p) {
		return
	}
	p, e := validateProfile(p, time.Now())
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", e.Error())
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, e = s.db.ExecContext(r.Context(), `INSERT INTO profile(id,display_name,birth_date,interests_json,created_at,updated_at) VALUES(1,?,?,?, ?,?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name,birth_date=excluded.birth_date,interests_json=excluded.interests_json,updated_at=excluded.updated_at`, p.DisplayName, p.BirthDate, encodeInterests(p.Interests), now, now)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось сохранить профиль")
		return
	}
	writeJSON(w, 200, p)
}

type Habit struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Completed bool   `json:"completed"`
}

func (s *Server) getHabits(w http.ResponseWriter, r *http.Request) {
	date, e := dateParam(r, "date", time.Now())
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	rows, e := s.db.QueryContext(r.Context(), `SELECT h.id,h.title,EXISTS(SELECT 1 FROM habit_completions c WHERE c.habit_id=h.id AND c.completion_date=?) FROM habits h WHERE h.archived_at IS NULL ORDER BY h.id`, date)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить привычки")
		return
	}
	defer rows.Close()
	out := []Habit{}
	for rows.Next() {
		var h Habit
		if e = rows.Scan(&h.ID, &h.Title, &h.Completed); e != nil {
			break
		}
		out = append(out, h)
	}
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить привычки")
		return
	}
	writeJSON(w, 200, map[string]any{"date": date, "habits": out})
}
func (s *Server) createHabit(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Title string `json:"title"`
	}
	if !decode(w, r, &x) {
		return
	}
	x.Title = strings.TrimSpace(x.Title)
	if x.Title == "" || len([]rune(x.Title)) > 100 {
		fail(w, 400, "VALIDATION_ERROR", "Название должно содержать от 1 до 100 символов")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, e := s.db.ExecContext(r.Context(), `INSERT INTO habits(title,created_at,updated_at) VALUES(?,?,?)`, x.Title, now, now)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось создать привычку")
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, 201, Habit{ID: id, Title: x.Title})
}
func habitID(r *http.Request) (int64, bool) {
	id, e := strconvID(r.PathValue("id"))
	return id, e == nil && id > 0
}
func strconvID(v string) (int64, error) { return strconv.ParseInt(strings.TrimSpace(v), 10, 64) }
func (s *Server) patchHabit(w http.ResponseWriter, r *http.Request) {
	id, ok := habitID(r)
	if !ok {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	var x struct {
		Title string `json:"title"`
	}
	if !decode(w, r, &x) {
		return
	}
	x.Title = strings.TrimSpace(x.Title)
	if x.Title == "" || len([]rune(x.Title)) > 100 {
		fail(w, 400, "VALIDATION_ERROR", "Название должно содержать от 1 до 100 символов")
		return
	}
	res, e := s.db.ExecContext(r.Context(), `UPDATE habits SET title=?,updated_at=? WHERE id=? AND archived_at IS NULL`, x.Title, time.Now().UTC().Format(time.RFC3339), id)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось изменить привычку")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "Привычка не найдена")
		return
	}
	writeJSON(w, 200, Habit{ID: id, Title: x.Title})
}
func (s *Server) archiveHabit(w http.ResponseWriter, r *http.Request) {
	id, ok := habitID(r)
	if !ok {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	res, e := s.db.ExecContext(r.Context(), `UPDATE habits SET archived_at=?,updated_at=? WHERE id=? AND archived_at IS NULL`, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339), id)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось архивировать привычку")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "Привычка не найдена")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) completion(w http.ResponseWriter, r *http.Request) {
	id, ok := habitID(r)
	if !ok {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	var x struct {
		Date      string `json:"date"`
		Completed bool   `json:"completed"`
	}
	if !decode(w, r, &x) {
		return
	}
	if _, e := ParseDate(x.Date); e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	if x.Completed {
		var exists int
		if e := s.db.QueryRowContext(r.Context(), `SELECT count(*) FROM habits WHERE id=? AND archived_at IS NULL`, id).Scan(&exists); e != nil {
			fail(w, 500, "INTERNAL", "Не удалось проверить привычку")
			return
		}
		if exists == 0 {
			fail(w, 404, "NOT_FOUND", "Привычка не найдена")
			return
		}
		_, e := s.db.ExecContext(r.Context(), `INSERT OR IGNORE INTO habit_completions(habit_id,completion_date,completed_at) SELECT id,?,? FROM habits WHERE id=? AND archived_at IS NULL`, x.Date, time.Now().UTC().Format(time.RFC3339), id)
		if e != nil {
			fail(w, 500, "INTERNAL", "Не удалось отметить привычку")
			return
		}
	} else {
		_, e := s.db.ExecContext(r.Context(), `DELETE FROM habit_completions WHERE habit_id=? AND completion_date=?`, id, x.Date)
		if e != nil {
			fail(w, 500, "INTERNAL", "Не удалось снять отметку")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"date": x.Date, "completed": x.Completed})
}
func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	id, ok := habitID(r)
	if !ok {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	now := time.Now()
	from, e := dateParam(r, "from", now.AddDate(0, 0, -29))
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная начальная дата")
		return
	}
	to, e := dateParam(r, "to", now)
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная конечная дата")
		return
	}
	dates, e := ParseDate(from)
	end, _ := ParseDate(to)
	if e != nil || dates.After(end) || end.Sub(dates) > 366*24*time.Hour {
		fail(w, 400, "VALIDATION_ERROR", "Период истории должен быть не более 366 дней")
		return
	}
	rows, e := s.db.QueryContext(r.Context(), `SELECT completion_date FROM habit_completions WHERE habit_id=? AND completion_date BETWEEN ? AND ? ORDER BY completion_date DESC`, id, from, to)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить историю")
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil {
			out = append(out, d)
		}
	}
	writeJSON(w, 200, map[string]any{"from": from, "to": to, "dates": out})
}

var affirmations = []string{"Сегодня я уделю внимание тому, что действительно важно.", "Мне можно двигаться небольшими шагами.", "Я замечаю свой прогресс и ценю усилия.", "Сегодня я оставляю место любопытству и отдыху.", "Я могу выбрать темп, который подходит мне."}
var horoscopes = []string{"День подходит для спокойного завершения начатого.", "Попробуйте оставить немного времени для нового интереса.", "Небольшой перерыв поможет взглянуть на задачу яснее.", "Разговор с близким человеком может подарить хорошую идею.", "Сегодня полезно заметить, что уже получилось."}

func hashIndex(v string, n int) int {
	var x uint64
	for i := range v {
		x = x*131 + uint64(v[i])
	}
	return int(x % uint64(n))
}
func (s *Server) daily(w http.ResponseWriter, r *http.Request) {
	d, e := dateParam(r, "date", time.Now())
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	out := map[string]any{"date": d, "affirmation": affirmations[hashIndex(d, len(affirmations))], "disclaimer": "Развлекательный контент. Не является прогнозом или рекомендацией"}
	var bd string
	e = s.db.QueryRowContext(r.Context(), `SELECT birth_date FROM profile WHERE id=1`).Scan(&bd)
	if e == nil {
		b, _ := ParseDate(bd)
		out["zodiac"] = Zodiac(b)
		out["horoscope"] = horoscopes[hashIndex(d+Zodiac(b), len(horoscopes))]
	}
	writeJSON(w, 200, out)
}

type Card struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Meaning     string `json:"meaning"`
	Date        string `json:"date"`
	DrawnAt     string `json:"drawnAt"`
	Image       string `json:"image"`
	Artist      string `json:"artist"`
	Edition     string `json:"edition"`
	SourcePage  string `json:"sourcePage"`
	OriginalURL string `json:"originalURL"`
	License     string `json:"license"`
}

type deckCard struct{ Key, Name, Meaning string }

var deck = []deckCard{{"fool", "Шут", "Открытость новому опыту и любопытство."}, {"magician", "Маг", "Сосредоточенность на доступных инструментах."}, {"priestess", "Верховная жрица", "Время прислушаться к собственным наблюдениям."}, {"empress", "Императрица", "Забота и внимание к тому, что растёт."}, {"emperor", "Император", "Структура может помочь навести порядок."}, {"hierophant", "Иерофант", "Обмен знаниями и традициями."}, {"lovers", "Влюблённые", "Важность согласованных решений."}, {"chariot", "Колесница", "Направление усилий к выбранной цели."}, {"strength", "Сила", "Терпение и мягкая настойчивость."}, {"hermit", "Отшельник", "Спокойное время для размышлений."}, {"wheel", "Колесо фортуны", "Изменения — повод пересмотреть привычный подход."}, {"justice", "Справедливость", "Взвешенный взгляд на разные стороны."}, {"hanged", "Повешенный", "Новый ракурс может быть полезен."}, {"death", "Смерть", "Завершение этапа освобождает место переменам."}, {"temperance", "Умеренность", "Баланс и последовательность."}, {"devil", "Дьявол", "Полезно заметить привычки и ограничения."}, {"tower", "Башня", "Перемены помогают увидеть слабые места."}, {"star", "Звезда", "Надежда и восстановление интереса."}, {"moon", "Луна", "Неопределённость приглашает к внимательности."}, {"sun", "Солнце", "Ясность и радость от простых вещей."}, {"judgement", "Суд", "Переосмысление предыдущего опыта."}, {"world", "Мир", "Завершённый цикл и целостный взгляд."}}

func (s *Server) getCard(ctx context.Context, date string) (Card, error) {
	var key, at string
	e := s.db.QueryRowContext(ctx, `SELECT card_key,drawn_at FROM tarot_draws WHERE selected_date=?`, date).Scan(&key, &at)
	if e != nil {
		return Card{}, e
	}
	for _, c := range deck {
		if c.Key == key {
			asset, ok := s.tarotAssets[c.Key]
			if !ok {
				return Card{}, fmt.Errorf("missing tarot asset metadata for %q", c.Key)
			}
			return Card{Key: c.Key, Name: c.Name, Meaning: c.Meaning, Date: date, DrawnAt: at, Image: asset.LocalPath, Artist: asset.Artist, Edition: asset.Edition, SourcePage: asset.SourcePage, OriginalURL: asset.OriginalURL, License: asset.License}, nil
		}
	}
	return Card{}, sql.ErrNoRows
}
func (s *Server) getTarot(w http.ResponseWriter, r *http.Request) {
	d, e := dateParam(r, "date", time.Now())
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	c, e := s.getCard(r.Context(), d)
	if errors.Is(e, sql.ErrNoRows) {
		writeJSON(w, 200, map[string]any{"date": d, "drawn": false})
		return
	}
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить карту")
		return
	}
	writeJSON(w, 200, map[string]any{"drawn": true, "card": c})
}
func (s *Server) drawTarot(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Date string `json:"date"`
	}
	if !decode(w, r, &x) {
		return
	}
	if _, e := ParseDate(x.Date); e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	n, e := rand.Int(rand.Reader, big.NewInt(int64(len(deck))))
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось вытянуть карту")
		return
	}
	c := deck[n.Int64()]
	at := time.Now().UTC().Format(time.RFC3339Nano)
	_, e = s.db.ExecContext(r.Context(), `INSERT OR IGNORE INTO tarot_draws(selected_date,card_key,drawn_at) VALUES(?,?,?)`, x.Date, c.Key, at)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось сохранить карту")
		return
	}
	card, e := s.getCard(r.Context(), x.Date)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить карту")
		return
	}
	writeJSON(w, 200, map[string]any{"drawn": true, "card": card})
}
func (s *Server) rollDice(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Date  string `json:"date"`
		Sides int    `json:"sides"`
	}
	if !decode(w, r, &x) {
		return
	}
	if _, e := ParseDate(x.Date); e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	valid := false
	for _, n := range []int{4, 6, 8, 10, 12, 20, 100} {
		if n == x.Sides {
			valid = true
		}
	}
	if !valid {
		fail(w, 400, "VALIDATION_ERROR", "Выберите кубик от d4 до d100 из доступных вариантов")
		return
	}
	n, e := rand.Int(rand.Reader, big.NewInt(int64(x.Sides)))
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось бросить кубик")
		return
	}
	result := int(n.Int64()) + 1
	at := time.Now().UTC().Format(time.RFC3339Nano)
	res, e := s.db.ExecContext(r.Context(), `INSERT INTO dice_rolls(selected_date,sides,result,rolled_at) VALUES(?,?,?,?)`, x.Date, x.Sides, result, at)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось сохранить результат")
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, 201, map[string]any{"id": id, "date": x.Date, "sides": x.Sides, "result": result, "rolledAt": at})
}
func (s *Server) diceHistory(w http.ResponseWriter, r *http.Request) {
	d, e := dateParam(r, "date", time.Now())
	if e != nil {
		fail(w, 400, "VALIDATION_ERROR", "Некорректная дата")
		return
	}
	rows, e := s.db.QueryContext(r.Context(), `SELECT id,sides,result,rolled_at FROM dice_rolls WHERE selected_date=? ORDER BY id DESC LIMIT 10`, d)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить историю")
		return
	}
	defer rows.Close()
	type Roll struct {
		ID       int64  `json:"id"`
		Sides    int    `json:"sides"`
		Result   int    `json:"result"`
		RolledAt string `json:"rolledAt"`
	}
	out := []Roll{}
	for rows.Next() {
		var x Roll
		if rows.Scan(&x.ID, &x.Sides, &x.Result, &x.RolledAt) == nil {
			out = append(out, x)
		}
	}
	writeJSON(w, 200, map[string]any{"date": d, "rolls": out})
}

type feedXML struct {
	XMLName xml.Name
	Channel struct {
		Items []feedItem `xml:"item"`
	} `xml:"channel"`
	Entries []feedItem `xml:"entry"`
}
type feedItem struct {
	Title         string   `xml:"title"`
	Link          feedLink `xml:"link"`
	Description   string   `xml:"description"`
	Summary       string   `xml:"summary"`
	Content       string   `xml:"encoded"`
	GUID          string   `xml:"guid"`
	ID            string   `xml:"id"`
	Published     string   `xml:"pubDate"`
	Updated       string   `xml:"updated"`
	PublishedAtom string   `xml:"published"`
}
type feedLink struct {
	Text string `xml:",chardata"`
	Href string `xml:"href,attr"`
}

var tags = regexp.MustCompile(`<[^>]*>`)
var spaces = regexp.MustCompile(`\s+`)

func plain(s string) string {
	s = tags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = spaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
func safeURL(raw string) bool {
	u, e := url.Parse(strings.TrimSpace(raw))
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
func parseTime(v string) string {
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC3339, time.RFC3339Nano} {
		if t, e := time.Parse(layout, strings.TrimSpace(v)); e == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}
func (s *Server) fetchSource(ctx context.Context, src Source) (int, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", src.URL, nil)
	if e != nil {
		return 0, e
	}
	req.Header.Set("User-Agent", "PersonalDashboard/1.0 (+local RSS reader)")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml")
	resp, e := s.client.Do(req)
	if e != nil {
		return 0, e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if e != nil {
		return 0, e
	}
	var f feedXML
	if e = xml.Unmarshal(data, &f); e != nil {
		return 0, e
	}
	items := f.Channel.Items
	if len(items) == 0 {
		items = f.Entries
	}
	count := 0
	for _, it := range items {
		title := plain(it.Title)
		if title == "" {
			continue
		}
		link := strings.TrimSpace(it.Link.Text)
		if link == "" {
			link = strings.TrimSpace(it.Link.Href)
		}
		if !safeURL(link) {
			continue
		}
		raw := it.Description
		if raw == "" {
			raw = it.Summary
		}
		if raw == "" {
			raw = it.Content
		}
		summary := plain(raw)
		if len([]rune(summary)) > 360 {
			summary = string([]rune(summary)[:360]) + "…"
		}
		id := it.GUID
		if id == "" {
			id = it.ID
		}
		if id == "" {
			id = link
		}
		pub := it.Published
		if pub == "" {
			pub = it.PublishedAtom
		}
		if pub == "" {
			pub = it.Updated
		}
		published := parseTime(pub)
		_, e = s.db.ExecContext(ctx, `INSERT INTO news_articles(source_id,external_id,title,summary,url,published_at,fetched_at) SELECT id,?,?,?,?,?,? FROM news_sources WHERE feed_url=? ON CONFLICT(source_id,external_id) DO UPDATE SET title=excluded.title,summary=excluded.summary,url=excluded.url,published_at=excluded.published_at,fetched_at=excluded.fetched_at`, id, title, summary, link, nullString(published), time.Now().UTC().Format(time.RFC3339), src.URL)
		if e == nil {
			count++
		}
	}
	if _, e = s.db.ExecContext(ctx, `UPDATE news_sources SET last_fetched_at=?,last_error=NULL WHERE feed_url=?`, time.Now().UTC().Format(time.RFC3339), src.URL); e != nil {
		return count, e
	}
	return count, nil
}
func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
func (s *Server) ensureSources(ctx context.Context) error {
	for _, src := range s.sources {
		enabled := 0
		if src.Enabled {
			enabled = 1
		}
		if !safeURL(src.URL) {
			return fmt.Errorf("invalid RSS URL")
		}
		if _, e := s.db.ExecContext(ctx, `INSERT INTO news_sources(name,feed_url,enabled) VALUES(?,?,?) ON CONFLICT(feed_url) DO UPDATE SET name=excluded.name,enabled=excluded.enabled`, src.Name, src.URL, enabled); e != nil {
			return e
		}
	}
	return nil
}
func (s *Server) refreshSources(ctx context.Context) (int, []string) {
	select {
	case s.refreshMu <- struct{}{}:
	case <-ctx.Done():
		return 0, []string{"Обновление новостей отменено"}
	}
	defer func() { <-s.refreshMu }()
	if !s.lastRefresh.IsZero() && time.Since(s.lastRefresh) < 2*time.Minute {
		return 0, []string{"Источники можно обновлять не чаще одного раза в 2 минуты"}
	}
	if e := s.ensureSources(ctx); e != nil {
		return 0, []string{"Не удалось загрузить конфигурацию источников"}
	}
	total := 0
	issues := []string{}
	for _, src := range s.sources {
		if !src.Enabled {
			continue
		}
		child, cancel := context.WithTimeout(ctx, 8*time.Second)
		n, e := s.fetchSource(child, src)
		cancel()
		if e != nil {
			_, _ = s.db.ExecContext(ctx, `UPDATE news_sources SET last_error=? WHERE feed_url=?`, e.Error(), src.URL)
			issues = append(issues, src.Name)
		} else {
			total += n
		}
	}
	s.lastRefresh = time.Now()
	return total, issues
}

func (s *Server) Refresh(ctx context.Context) (int, []string) { return s.refreshSources(ctx) }

type Article struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	URL         string   `json:"url"`
	Source      string   `json:"source"`
	PublishedAt string   `json:"publishedAt"`
	Feedback    string   `json:"feedback"`
	Score       int      `json:"score"`
	Reasons     []string `json:"reasons"`
}

var keywordGroups = map[string][]string{"технологии": {"технолог", "tech", "гаджет", "цифров", "интернет", "ai", "ии"}, "программирование": {"программ", "разработ", "код", "software", "developer"}, "игры": {"игр", "game", "gaming", "playstation", "xbox"}, "наука": {"наук", "science", "исследован", "космос", "space", "nasa"}, "культура": {"культур", "театр", "выставк", "искусств"}, "кино и сериалы": {"кино", "фильм", "сериал", "movie"}, "музыка": {"музык", "альбом", "concert"}, "спорт": {"спорт", "матч", "football", "футбол"}, "путешествия": {"путешеств", "туризм", "travel"}, "экономика": {"эконом", "рынок", "бизнес", "финанс"}, "мировые события": {"мир", "страна", "правительств", "выбор", "конфликт"}, "образование": {"образован", "университет", "школ", "учен"}, "автомобили": {"автомоб", "машин", "авто", "car"}, "природа": {"природ", "климат", "эколог", "животн"}}

func articleTopics(a Article) []string {
	txt := strings.ToLower(a.Title + " " + a.Summary)
	out := []string{}
	for topic, words := range keywordGroups {
		for _, word := range words {
			if strings.Contains(txt, word) {
				out = append(out, topic)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
func scoreArticle(a *Article, interests []string, recent time.Time) {
	scoreArticleWithSignals(a, interests, nil, recent)
}
func scoreArticleWithSignals(a *Article, interests []string, signals map[string]int, recent time.Time) {
	txt := strings.ToLower(a.Title + " " + a.Summary)
	topics := articleTopics(*a)
	for _, interest := range interests {
		k := strings.ToLower(strings.TrimSpace(interest))
		if k == "" {
			continue
		}
		matched := false
		if strings.Contains(strings.ToLower(a.Title), k) {
			a.Score += 5
			a.Reasons = append(a.Reasons, "Совпадает с интересом «"+interest+"» в заголовке (+5)")
			matched = true
		} else if strings.Contains(txt, k) {
			a.Score += 2
			a.Reasons = append(a.Reasons, "Совпадает с интересом «"+interest+"» в описании (+2)")
			matched = true
		}
		for t, words := range keywordGroups {
			if strings.EqualFold(t, k) {
				for _, w := range words {
					if strings.Contains(txt, w) {
						a.Score += 4
						a.Reasons = append(a.Reasons, "Тема совпадает с интересом «"+interest+"» (+4)")
						matched = true
						break
					}
				}
			}
		}
		_ = matched
	}
	for _, topic := range topics {
		if delta := signals[topic]; delta != 0 {
			a.Score += delta
			if delta > 0 {
				a.Reasons = append(a.Reasons, fmt.Sprintf("Позиция повышена по вашим отметкам на тему «%s» (+%d)", topic, delta))
			} else {
				a.Reasons = append(a.Reasons, fmt.Sprintf("Позиция снижена по вашим отметкам на тему «%s» (%d)", topic, delta))
			}
		}
	}
	if a.PublishedAt != "" {
		if p, e := time.Parse(time.RFC3339, a.PublishedAt); e == nil && recent.Sub(p) < 48*time.Hour && recent.Sub(p) >= -time.Hour {
			a.Score += 1
			a.Reasons = append(a.Reasons, "Материал опубликован недавно (+1)")
		}
	}
	switch a.Feedback {
	case "like":
		a.Score += 3
		a.Reasons = append(a.Reasons, "Вы отметили этот материал как интересный (+3)")
	case "dislike":
		a.Score -= 5
		a.Reasons = append(a.Reasons, "Вы отметили этот материал как неинтересный (-5)")
	}
	if len(a.Reasons) == 0 {
		a.Reasons = append(a.Reasons, "Нейтральная позиция в подборке (0)")
	}
}
func (s *Server) news(w http.ResponseWriter, r *http.Request) {
	rows, e := s.db.QueryContext(r.Context(), `SELECT a.id,a.title,a.summary,a.url,s.name,COALESCE(a.published_at,''),COALESCE(f.value,'') FROM news_articles a JOIN news_sources s ON s.id=a.source_id LEFT JOIN news_feedback f ON f.article_id=a.id WHERE s.enabled=1 AND a.url LIKE 'http%' ORDER BY COALESCE(a.published_at,a.fetched_at) DESC LIMIT 100`)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось загрузить новости")
		return
	}
	defer rows.Close()
	articles := []Article{}
	for rows.Next() {
		var a Article
		if rows.Scan(&a.ID, &a.Title, &a.Summary, &a.URL, &a.Source, &a.PublishedAt, &a.Feedback) == nil {
			if safeURL(a.URL) {
				articles = append(articles, a)
			}
		}
	}
	var interests []string
	var raw string
	if s.db.QueryRowContext(r.Context(), `SELECT interests_json FROM profile WHERE id=1`).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &interests)
	}
	signals := reactionSignals(r.Context(), s.db)
	for i := range articles {
		scoreArticleWithSignals(&articles[i], interests, signals, time.Now())
	}
	sort.SliceStable(articles, func(i, j int) bool { return articles[i].Score > articles[j].Score })
	if len(articles) > 12 {
		articles = articles[:12]
	}
	issues := []string{}
	stale := false
	for _, src := range s.sources {
		if src.Enabled {
			var at, lastError sql.NullString
			e := s.db.QueryRowContext(r.Context(), `SELECT last_fetched_at,last_error FROM news_sources WHERE feed_url=?`, src.URL).Scan(&at, &lastError)
			if e != nil || !at.Valid {
				issues = append(issues, src.Name)
			} else if lastError.Valid && lastError.String != "" {
				issues = append(issues, src.Name)
				stale = true
			}
		}
	}
	writeJSON(w, 200, map[string]any{"articles": articles, "sources": s.sources, "issues": issues, "stale": stale, "updatedAt": s.lastRefresh})
}
func reactionSignals(ctx context.Context, db *sql.DB) map[string]int {
	rows, err := db.QueryContext(ctx, `SELECT a.title,a.summary,f.value FROM news_feedback f JOIN news_articles a ON a.id=f.article_id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	values := map[string]int{}
	for rows.Next() {
		var a Article
		var value string
		if rows.Scan(&a.Title, &a.Summary, &value) != nil {
			continue
		}
		delta := 3
		if value == "dislike" {
			delta = -5
		}
		for _, topic := range articleTopics(a) {
			values[topic] += delta
			if values[topic] > 15 {
				values[topic] = 15
			}
			if values[topic] < -15 {
				values[topic] = -15
			}
		}
	}
	return values
}
func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	n, issues := s.refreshSources(r.Context())
	writeJSON(w, 200, map[string]any{"saved": n, "issues": issues})
}
func (s *Server) putFeedback(w http.ResponseWriter, r *http.Request) {
	id, e := strconvID(r.PathValue("id"))
	if e != nil || id < 1 {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	var x struct {
		Value string `json:"value"`
	}
	if !decode(w, r, &x) {
		return
	}
	if x.Value != "like" && x.Value != "dislike" {
		fail(w, 400, "VALIDATION_ERROR", "Реакция должна быть like или dislike")
		return
	}
	res, e := s.db.ExecContext(r.Context(), `INSERT INTO news_feedback(article_id,value,updated_at) SELECT id,?,? FROM news_articles WHERE id=? ON CONFLICT(article_id) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, x.Value, time.Now().UTC().Format(time.RFC3339), id)
	if e != nil {
		fail(w, 500, "INTERNAL", "Не удалось сохранить реакцию")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		e = s.db.QueryRowContext(r.Context(), `SELECT count(*) FROM news_articles WHERE id=?`, id).Scan(&exists)
		if e != nil || exists == 0 {
			fail(w, 404, "NOT_FOUND", "Новость не найдена")
			return
		}
	}
	writeJSON(w, 200, map[string]string{"value": x.Value})
}
func (s *Server) deleteFeedback(w http.ResponseWriter, r *http.Request) {
	id, e := strconvID(r.PathValue("id"))
	if e != nil || id < 1 {
		fail(w, 400, "VALIDATION_ERROR", "Некорректный идентификатор")
		return
	}
	if _, e = s.db.ExecContext(r.Context(), `DELETE FROM news_feedback WHERE article_id=?`, id); e != nil {
		fail(w, 500, "INTERNAL", "Не удалось удалить реакцию")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) resetAdaptation(w http.ResponseWriter, r *http.Request) {
	if _, e := s.db.ExecContext(r.Context(), `DELETE FROM news_feedback`); e != nil {
		fail(w, 500, "INTERNAL", "Не удалось сбросить адаптацию")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "reset"})
}

func Open(path string) (*sql.DB, error) { return openStore(path) }
func Today() string                     { return time.Now().Format("2006-01-02") }
func LoadConfig() (string, string) {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8081"
	}
	db := os.Getenv("DATABASE_PATH")
	if db == "" {
		db = "./data/dashboard.db"
	}
	src := os.Getenv("NEWS_SOURCES")
	if src == "" {
		src = "config/news_sources.json"
	}
	if !filepath.IsAbs(src) {
		src = filepath.Clean(src)
	}
	return addr, src
}
