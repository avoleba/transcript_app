package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "time/tzdata"
)

//go:embed static/index.html
var indexHTML []byte

type request struct {
	Transcript string `json:"transcript"`
}

type response struct {
	Summary string `json:"summary"`
	Tasks   []Task `json:"tasks"`
}

type Task struct {
	Description  string     `json:"description"`
	Assignee     flexString `json:"assignee,omitempty"`
	Deadline     flexString `json:"deadline,omitempty"`
	DeadlineDate flexString `json:"deadline_date,omitempty"`
}

// flexString accepts a string, null, or bool from the model.
type flexString string

func (s flexString) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(s))
}

func (s *flexString) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" || string(data) == "false" || string(data) == "true" {
		*s = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	*s = flexString(strings.TrimSpace(text))
	return nil
}

type openAIRequest struct {
	Model          string    `json:"model"`
	Messages       []message `json:"messages"`
	Temperature    float64   `json:"temperature"`
	ResponseFormat any       `json:"response_format"`
}
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type openAIResponse struct {
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/summarize", summarize)
	addr := os.Getenv("ADDR")
	if addr == "" {
		if port := os.Getenv("PORT"); port != "" {
			addr = ":" + port
		} else {
			addr = ":8080"
		}
	}
	srv := &http.Server{Addr: addr, Handler: withCORS(mux), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}

func summarize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in request
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Передайте текст встречи в формате JSON."})
		return
	}
	if strings.TrimSpace(in.Transcript) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Введите текст встречи."})
		return
	}
	key := strings.TrimSpace(os.Getenv("LLM_API_KEY"))
	if key == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Сервис пока не настроен: отсутствует ключ языковой модели."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	out, err := generate(ctx, key, in.Transcript)
	if err != nil {
		log.Printf("summarization failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Не удалось обработать встречу. Попробуйте ещё раз."})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func generate(ctx context.Context, key, transcript string) (response, error) {
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = "openai/gpt-oss-120b"
	}
	baseURL := strings.TrimRight(os.Getenv("LLM_BASE_URL"), "/")
	if baseURL == "" {
		baseURL = "https://api.groq.com/openai/v1"
	}
	today := nowMoscow().Format("2006-01-02")
	prompt := `Сегодняшняя дата: ` + today + `. Подготовь краткое резюме встречи и список конкретных задач. Используй только сведения из расшифровки.

Правила:
- description — что нужно сделать, в инфинитиве и с заглавной буквы: «Подготовить макет», а не «подготовим макет» и не «Аня подготовит макет».
- assignee указывай, если исполнитель назван по имени или если говорящий берёт задачу на себя: «я сделаю», «обновлю», «подготовим», «возьму». Тогда assignee — имя этого говорящего из реплики. Если исполнитель неясен, поле не заполняй.
- deadline указывай только если срок назван. Фразы вроде «без срока» значат, что deadline и deadline_date заполнять не нужно.
- deadline_date — срок в формате YYYY-MM-DD, если его можно вычислить от сегодняшней даты.
- Не выдумывай задачи, людей и сроки.

Если задач не обсуждали, верни пустой массив tasks. Верни строго JSON с полями summary (строка) и tasks (массив объектов description, assignee, deadline, deadline_date). Пиши по-русски.`
	payload := openAIRequest{
		Model:          model,
		Temperature:    0,
		ResponseFormat: meetingNotesSchema(),
		Messages:       []message{{"system", prompt}, {"user", transcript}},
	}
	content, err := completeJSON(ctx, key, baseURL, payload)
	if err != nil {
		// JSON mode on Groq can fail once with 400 json_validate_failed; retry usually succeeds.
		if strings.Contains(err.Error(), "400") {
			content, err = completeJSON(ctx, key, baseURL, payload)
		}
		if err != nil {
			return response{}, err
		}
	}
	var out response
	if err = json.Unmarshal([]byte(content), &out); err != nil {
		return response{}, err
	}
	if strings.TrimSpace(out.Summary) == "" {
		return response{}, errors.New("model returned no summary")
	}
	if out.Tasks == nil {
		out.Tasks = []Task{}
	}
	now := nowMoscow()
	normalizeTaskDates(out.Tasks, now)
	sortTasksByDate(out.Tasks)
	return out, nil
}

func meetingNotesSchema() map[string]any {
	task := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"description", "assignee", "deadline", "deadline_date"},
		"properties": map[string]any{
			"description":   map[string]any{"type": "string"},
			"assignee":      map[string]any{"type": []string{"string", "null"}},
			"deadline":      map[string]any{"type": []string{"string", "null"}},
			"deadline_date": map[string]any{"type": []string{"string", "null"}},
		},
	}
	return map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "meeting_notes",
			"strict": true,
			"schema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"summary", "tasks"},
				"properties": map[string]any{
					"summary": map[string]any{"type": "string"},
					"tasks":   map[string]any{"type": "array", "items": task},
				},
			},
		},
	}
}

func completeJSON(ctx context.Context, key, baseURL string, payload openAIRequest) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 85 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("provider returned %s: %s", res.Status, strings.TrimSpace(string(data)))
	}
	var envelope openAIResponse
	if err = json.Unmarshal(data, &envelope); err != nil {
		return "", err
	}
	if len(envelope.Choices) == 0 {
		return "", errors.New("empty model response")
	}
	return envelope.Choices[0].Message.Content, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func nowMoscow() time.Time {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		loc = time.FixedZone("MSK", 3*3600)
	}
	return time.Now().In(loc)
}

func normalizeTaskDates(tasks []Task, now time.Time) {
	for i := range tasks {
		// Prefer the phrase from the transcript: the model can invent a wrong ISO date.
		if d, ok := parseDeadline(string(tasks[i].Deadline), now); ok {
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		if d, ok := parseISODate(string(tasks[i].DeadlineDate)); ok {
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		if d, ok := parseDeadline(string(tasks[i].DeadlineDate), now); ok {
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		tasks[i].DeadlineDate = ""
	}
}

func sortTasksByDate(tasks []Task) {
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := tasks[i].DeadlineDate, tasks[j].DeadlineDate
		if a == b {
			return false
		}
		if a == "" {
			return false
		}
		if b == "" {
			return true
		}
		return a < b
	})
}

func parseISODate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

var (
	reISO      = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})\b`)
	reNumeric  = regexp.MustCompile(`\b(\d{1,2})[./](\d{1,2})(?:[./](\d{2,4}))?\b`)
	reDayMonth = regexp.MustCompile(`(?:^|[^\p{L}\d])(\d{1,2})\s+(январ[яе]|феврал[яе]|март[ае]?|апрел[яе]|ма[йяе]|июн[яе]|июл[яе]|август[ае]?|сентябр[яе]|октябр[яе]|ноябр[яе]|декабр[яе])(?:\s+(\d{4}))?(?:$|[^\p{L}\d])`)
	reInDays   = regexp.MustCompile(`через\s+(\d+)\s+дн`)
	reWeekday  = regexp.MustCompile(`(?:^|[^\p{L}])(понедельник[аеу]?|вторник[аеу]?|сред[ауые]|четверг[аеу]?|пятниц[аыуе]|суббот[аыуе]|воскресень[еяю])(?:$|[^\p{L}])`)
)

var russianMonths = map[string]time.Month{
	"январ":   time.January,
	"феврал":  time.February,
	"март":    time.March,
	"апрел":   time.April,
	"май":     time.May,
	"мая":     time.May,
	"мае":     time.May,
	"июн":     time.June,
	"июл":     time.July,
	"август":  time.August,
	"сентябр": time.September,
	"октябр":  time.October,
	"ноябр":   time.November,
	"декабр":  time.December,
}

var russianWeekdays = []struct {
	prefix string
	day    time.Weekday
}{
	{"понедельник", time.Monday},
	{"вторник", time.Tuesday},
	{"сред", time.Wednesday},
	{"четверг", time.Thursday},
	{"пятниц", time.Friday},
	{"суббот", time.Saturday},
	{"воскресень", time.Sunday},
}

func parseDeadline(s string, now time.Time) (time.Time, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return time.Time{}, false
	}
	today := truncateDay(now)

	if m := reISO.FindStringSubmatch(s); m != nil {
		return parseISODate(m[1])
	}
	if m := reNumeric.FindStringSubmatch(s); m != nil {
		day, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		year := today.Year()
		if m[3] != "" {
			year, _ = strconv.Atoi(m[3])
			if year < 100 {
				year += 2000
			}
		}
		if t, ok := makeDate(year, time.Month(month), day); ok {
			if m[3] == "" && t.Before(today) {
				t = t.AddDate(1, 0, 0)
			}
			return t, true
		}
	}
	if m := reDayMonth.FindStringSubmatch(s); m != nil {
		day, _ := strconv.Atoi(m[1])
		month, ok := monthFromRussian(m[2])
		if !ok {
			return time.Time{}, false
		}
		year := today.Year()
		if m[3] != "" {
			year, _ = strconv.Atoi(m[3])
		}
		if t, ok := makeDate(year, month, day); ok {
			if m[3] == "" && t.Before(today) {
				t = t.AddDate(1, 0, 0)
			}
			return t, true
		}
	}

	switch {
	case strings.Contains(s, "послезавтра"):
		return today.AddDate(0, 0, 2), true
	case strings.Contains(s, "завтра"):
		return today.AddDate(0, 0, 1), true
	case strings.Contains(s, "сегодня"):
		return today, true
	}

	if m := reInDays.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		return today.AddDate(0, 0, n), true
	}
	if strings.Contains(s, "через неделю") || strings.Contains(s, "через 1 неделю") {
		return today.AddDate(0, 0, 7), true
	}

	if strings.Contains(s, "конц") && strings.Contains(s, "недел") {
		return endOfWeek(today), true
	}
	if strings.Contains(s, "конц") && strings.Contains(s, "месяц") {
		return endOfMonth(today), true
	}

	if m := reWeekday.FindStringSubmatch(s); m != nil {
		wd, ok := weekdayFromRussian(m[1])
		if !ok {
			return time.Time{}, false
		}
		forceNext := strings.Contains(s, "следующ")
		return nextWeekday(today, wd, forceNext), true
	}

	return time.Time{}, false
}

func monthFromRussian(word string) (time.Month, bool) {
	word = strings.ToLower(word)
	for prefix, month := range russianMonths {
		if strings.HasPrefix(word, prefix) {
			return month, true
		}
	}
	return 0, false
}

func weekdayFromRussian(word string) (time.Weekday, bool) {
	word = strings.ToLower(word)
	for _, item := range russianWeekdays {
		if strings.HasPrefix(word, item.prefix) {
			return item.day, true
		}
	}
	return 0, false
}

func nextWeekday(today time.Time, wd time.Weekday, forceNext bool) time.Time {
	delta := int(wd - today.Weekday())
	if delta < 0 {
		delta += 7
	}
	if forceNext && delta == 0 {
		delta = 7
	}
	return today.AddDate(0, 0, delta)
}

func endOfWeek(today time.Time) time.Time {
	if today.Weekday() == time.Sunday {
		return today
	}
	return today.AddDate(0, 0, int(time.Sunday-today.Weekday()+7)%7)
}

func endOfMonth(today time.Time) time.Time {
	firstNext := time.Date(today.Year(), today.Month()+1, 1, 0, 0, 0, 0, today.Location())
	return firstNext.AddDate(0, 0, -1)
}

func makeDate(year int, month time.Month, day int) (time.Time, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if t.Day() != day || t.Month() != month {
		return time.Time{}, false
	}
	return t, true
}

func truncateDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
