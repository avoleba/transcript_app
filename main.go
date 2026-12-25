package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

//go:embed all:static
var staticFS embed.FS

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
	Model           string    `json:"model"`
	Messages        []message `json:"messages"`
	Temperature     float64   `json:"temperature"`
	MaxTokens       int       `json:"max_tokens,omitempty"`
	ReasoningEffort string    `json:"reasoning_effort,omitempty"`
	ResponseFormat  any       `json:"response_format"`
}
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type openAIResponse struct {
	Choices []struct {
		FinishReason string  `json:"finish_reason"`
		Message      message `json:"message"`
	} `json:"choices"`
}

func main() {
	staticRoot, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(staticRoot)))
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
		msg := "Не удалось обработать встречу. Попробуйте ещё раз."
		if strings.Contains(err.Error(), "429") {
			msg = "Лимит бесплатных запросов на эту минуту исчерпан. Подождите около 20 секунд и попробуйте ещё раз."
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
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
	now := nowMoscow()
	ref := referenceDate(transcript, now)
	today := now.Format("2006-01-02")
	prompt := `Сегодняшняя дата: ` + today + `. Дата встречи: ` + ref.Format("2006-01-02") + `. Подготовь краткое резюме встречи и полный список конкретных задач. Используй только сведения из расшифровки.

Правила:
- Включай каждую договорённость о работе: обещание («я закончу», «проверю»), поручение («нужно провести») и предложение взять задачу («могу начать»). Не пропускай задачу только потому, что у неё нет исполнителя или срок зависит от другой задачи.
- Если один участник называет работу, а другой соглашается её сделать, это одна задача: description — сама работа, assignee — тот, кто взялся, deadline — названный срок. Не заменяй конкретную работу общей фразой вроде «Начать работу».
- Разные действия оформляй отдельными задачами. Не склеивай работу разных людей. Связанные шаги одного человека по одной цели можно оставить одной задачей: «Проверить тексты и отправить правки».
- Не дублируй одну работу двумя пунктами: начало и выполнение одной задачи — это одна задача.
- description — что нужно сделать, в инфинитиве и с заглавной буквы: «Подготовить макет», а не «подготовим макет» и не «Аня подготовит макет».
- assignee указывай, если исполнитель назван по имени или если говорящий берёт задачу на себя: «я сделаю», «обновлю», «проверю», «закончу», «могу начать», «возьму». Тогда assignee — имя этого говорящего из реплики. Если исполнитель неясен, поле не заполняй.
- deadline указывай, если срок назван явно или его можно понять из договорённости: «к пятнице», «до четверга», «в понедельник, когда будут готовы макет и тексты». Если рядом названа календарная дата, сохрани её целиком: «к пятнице, 25 декабря», а не только «к пятнице». Фразы вроде «без срока» значат, что deadline и deadline_date заполнять не нужно.
- deadline_date — срок в формате YYYY-MM-DD. Считай его от даты встречи, а не переноси прошедший день на следующий год. Если названы и день недели, и число, бери это число.
- Статус работы («готово 80%») сам по себе не задача, если никто не взялся это доделать. Обсуждение следующей встречи тоже не задача.
- Не выдумывай задачи, людей и сроки.
- Если задач много, формулируй description коротко, без повторения всего обсуждения.

Если задач не обсуждали, верни пустой массив tasks. Верни строго JSON с полями summary (строка) и tasks (массив объектов description, assignee, deadline, deadline_date). Пиши по-русски.`
	maxTokens := 3072
	effort := "medium"
	if len([]rune(transcript)) > 4000 {
		// Long meetings need room for the JSON answer: reasoning tokens share max_tokens.
		maxTokens = 4096
		effort = "low"
	}
	payload := openAIRequest{
		Model:          model,
		Temperature:    0,
		MaxTokens:      maxTokens,
		ResponseFormat: meetingNotesSchema(),
		Messages:       []message{{"system", prompt}, {"user", transcript}},
	}
	if strings.Contains(model, "gpt-oss") {
		payload.ReasoningEffort = effort
	}
	content, err := completeJSON(ctx, key, baseURL, payload)
	if err != nil && isRetryableModelError(err) {
		retry := roomierPayload(payload)
		content, err = completeJSON(ctx, key, baseURL, retry)
	}
	if err != nil && isJSONValidateError(err) {
		fallback := roomierPayload(payload)
		fallback.ResponseFormat = map[string]string{"type": "json_object"}
		content, err = completeJSON(ctx, key, baseURL, fallback)
	}
	if err != nil && strings.Contains(err.Error(), "429") {
		if waitErr := waitForRetry(ctx, retryDelay(err)); waitErr != nil {
			return response{}, waitErr
		}
		content, err = completeJSON(ctx, key, baseURL, roomierPayload(payload))
	}
	if err != nil {
		return response{}, err
	}
	var out response
	if err = json.Unmarshal([]byte(extractJSONObject(content)), &out); err != nil {
		retry := roomierPayload(payload)
		retry.ResponseFormat = map[string]string{"type": "json_object"}
		content, retryErr := completeJSON(ctx, key, baseURL, retry)
		if retryErr != nil {
			return response{}, err
		}
		if err = json.Unmarshal([]byte(extractJSONObject(content)), &out); err != nil {
			return response{}, err
		}
	}
	if strings.TrimSpace(out.Summary) == "" {
		return response{}, errors.New("model returned no summary")
	}
	if out.Tasks == nil {
		out.Tasks = []Task{}
	}
	normalizeTaskDates(out.Tasks, transcript, ref)
	out.Tasks = collapseDuplicateTasks(out.Tasks)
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
	content := strings.TrimSpace(envelope.Choices[0].Message.Content)
	if content == "" {
		reason := strings.TrimSpace(envelope.Choices[0].FinishReason)
		if reason == "" {
			reason = "empty"
		}
		return "", fmt.Errorf("empty model response: %s", reason)
	}
	return content, nil
}

func isJSONValidateError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "400") || strings.Contains(msg, "json_validate_failed")
}

func isRetryableModelError(err error) bool {
	msg := err.Error()
	return isJSONValidateError(err) || strings.Contains(msg, "empty model response")
}

func roomierPayload(payload openAIRequest) openAIRequest {
	retry := payload
	if retry.MaxTokens < 4096 {
		retry.MaxTokens = 4096
	}
	if retry.ReasoningEffort != "" {
		retry.ReasoningEffort = "low"
	}
	return retry
}

func extractJSONObject(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func retryDelay(err error) time.Duration {
	const fallback = 20 * time.Second
	msg := err.Error()
	_, after, ok := strings.Cut(msg, "try again in ")
	if !ok {
		return fallback
	}
	num := after
	if i := strings.IndexAny(num, "sS "); i >= 0 {
		num = num[:i]
	}
	seconds, parseErr := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if parseErr != nil || seconds <= 0 {
		return fallback
	}
	delay := time.Duration((seconds + 0.5) * float64(time.Second))
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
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

func normalizeTaskDates(tasks []Task, transcript string, now time.Time) {
	hints := weekdayDateHints(transcript, now)
	latest := latestTranscriptDate(transcript, now)
	for i := range tasks {
		phrase := string(tasks[i].Deadline)
		// Prefer the phrase from the meeting: the model can invent a wrong ISO date
		// or shorten "к пятнице, 25 декабря" to "к пятнице".
		if d, ok := resolveDeadline(phrase, transcript, hints, latest, now); ok {
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		if d, ok := parseISODate(string(tasks[i].DeadlineDate)); ok {
			if hint, found := hints[d.Weekday()]; found && phrase == "" {
				d = hint
			}
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		if d, ok := resolveDeadline(string(tasks[i].DeadlineDate), transcript, hints, latest, now); ok {
			tasks[i].DeadlineDate = flexString(d.Format("2006-01-02"))
			continue
		}
		tasks[i].DeadlineDate = ""
	}
}

func resolveDeadline(phrase, transcript string, hints map[time.Weekday]time.Time, latest time.Time, now time.Time) (time.Time, bool) {
	phrase = strings.TrimSpace(phrase)
	if phrase == "" {
		return time.Time{}, false
	}
	lower := strings.ToLower(phrase)
	if d, hasDate := parseCalendarDate(lower, truncateDay(now)); hasDate {
		if wd, hasWeekday := weekdayFromPhrase(lower); hasWeekday && d.Weekday() != wd {
			return nextWeekday(truncateDay(now), wd, strings.Contains(lower, "следующ")), true
		}
		return d, true
	}
	if wd, hasWeekday := weekdayFromPhrase(lower); hasWeekday {
		if hint, ok := hints[wd]; ok {
			return hint, true
		}
		if !latest.IsZero() && weekdayDependsOnReady(wd, phrase, transcript) {
			return nextWeekday(latest, wd, false), true
		}
	}
	return parseDeadline(phrase, now)
}

func weekdayDateHints(transcript string, now time.Time) map[time.Weekday]time.Time {
	hints := map[time.Weekday]time.Time{}
	today := truncateDay(now)
	for _, line := range strings.Split(transcript, "\n") {
		lower := strings.ToLower(line)
		wd, hasWeekday := weekdayFromPhrase(lower)
		date, hasDate := parseCalendarDate(lower, today)
		if hasWeekday && hasDate && date.Weekday() == wd {
			hints[wd] = date
		}
	}
	return hints
}

func latestTranscriptDate(transcript string, now time.Time) time.Time {
	today := truncateDay(now)
	latest := time.Time{}
	for _, line := range strings.Split(transcript, "\n") {
		date, ok := parseCalendarDate(strings.ToLower(line), today)
		if !ok {
			continue
		}
		if latest.IsZero() || date.After(latest) {
			latest = date
		}
	}
	return latest
}

func weekdayDependsOnReady(wd time.Weekday, phrase, transcript string) bool {
	text := strings.ToLower(phrase + "\n" + transcript)
	if !strings.Contains(text, "когда будут") && !strings.Contains(text, "когда готов") && !strings.Contains(text, "после этого") {
		return false
	}
	if found, ok := weekdayFromPhrase(strings.ToLower(phrase)); ok && found == wd {
		return strings.Contains(strings.ToLower(phrase), "когда") || strings.Contains(strings.ToLower(phrase), "после") || transcriptWeekdayDepends(wd, transcript)
	}
	return transcriptWeekdayDepends(wd, transcript)
}

func transcriptWeekdayDepends(wd time.Weekday, transcript string) bool {
	for _, line := range strings.Split(transcript, "\n") {
		lower := strings.ToLower(line)
		found, ok := weekdayFromPhrase(lower)
		if !ok || found != wd {
			continue
		}
		if strings.Contains(lower, "когда будут") || strings.Contains(lower, "когда готов") || strings.Contains(lower, "после") {
			return true
		}
	}
	return false
}

func collapseDuplicateTasks(tasks []Task) []Task {
	out := make([]Task, 0, len(tasks))
	index := map[string]int{}
	for _, task := range tasks {
		key := duplicateTaskKey(task.Description)
		if key == "" {
			out = append(out, task)
			continue
		}
		if i, ok := index[key]; ok {
			out[i] = mergeTasks(out[i], task)
			continue
		}
		index[key] = len(out)
		out = append(out, task)
	}
	return out
}

func duplicateTaskKey(description string) string {
	s := strings.ToLower(strings.TrimSpace(description))
	for _, prefix := range []string{"начать ", "провести ", "выполнить ", "сделать "} {
		s = strings.TrimPrefix(s, prefix)
	}
	return strings.TrimSpace(s)
}

func mergeTasks(keep, extra Task) Task {
	keepDesc := strings.ToLower(strings.TrimSpace(keep.Description))
	extraDesc := strings.ToLower(strings.TrimSpace(extra.Description))
	if strings.HasPrefix(keepDesc, "начать ") && !strings.HasPrefix(extraDesc, "начать ") {
		keep.Description = extra.Description
	}
	if keep.Assignee == "" {
		keep.Assignee = extra.Assignee
	}
	if keep.Deadline == "" {
		keep.Deadline = extra.Deadline
	}
	if keep.DeadlineDate == "" {
		keep.DeadlineDate = extra.DeadlineDate
	}
	return keep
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
	date, hasDate := parseCalendarDate(s, today)
	weekday, hasWeekday := weekdayFromPhrase(s)
	if hasDate && hasWeekday && date.Weekday() != weekday {
		return nextWeekday(today, weekday, strings.Contains(s, "следующ")), true
	}
	if hasDate {
		return date, true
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

func weekdayFromPhrase(s string) (time.Weekday, bool) {
	m := reWeekday.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	return weekdayFromRussian(m[1])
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

func referenceDate(transcript string, now time.Time) time.Time {
	today := truncateDay(now)
	firstLine := strings.TrimSpace(strings.Split(transcript, "\n")[0])
	if firstLine == "" {
		return today
	}
	if d, ok := parseCalendarDate(firstLine, today); ok {
		return d
	}
	return today
}

func parseCalendarDate(s string, today time.Time) (time.Time, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return time.Time{}, false
	}
	if m := reISO.FindStringSubmatch(s); m != nil {
		return parseISODate(m[1])
	}
	if m := reNumeric.FindStringSubmatch(s); m != nil {
		day, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		if m[3] == "" {
			return nearestDate(today, time.Month(month), day)
		}
		year, _ := strconv.Atoi(m[3])
		if year < 100 {
			year += 2000
		}
		return makeDate(year, time.Month(month), day)
	}
	if m := reDayMonth.FindStringSubmatch(s); m != nil {
		day, _ := strconv.Atoi(m[1])
		month, ok := monthFromRussian(m[2])
		if !ok {
			return time.Time{}, false
		}
		if m[3] != "" {
			year, _ := strconv.Atoi(m[3])
			return makeDate(year, month, day)
		}
		return nearestDate(today, month, day)
	}
	return time.Time{}, false
}

func nearestDate(today time.Time, month time.Month, day int) (time.Time, bool) {
	best := time.Time{}
	bestAbs := -1
	for _, year := range []int{today.Year() - 1, today.Year(), today.Year() + 1} {
		t, ok := makeDate(year, month, day)
		if !ok {
			continue
		}
		diff := int(t.Sub(today).Hours() / 24)
		if diff < 0 {
			diff = -diff
		}
		if bestAbs < 0 || diff < bestAbs || (diff == bestAbs && !t.Before(today)) {
			best = t
			bestAbs = diff
		}
	}
	if bestAbs < 0 {
		return time.Time{}, false
	}
	return best, true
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
