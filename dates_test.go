package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestParseDeadline(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) // Sunday
	cases := []struct {
		in   string
		want string
	}{
		{"2026-12-25", "2026-12-25"},
		{"25.12.2026", "2026-12-25"},
		{"25 декабря", "2026-12-25"},
		{"пятница", "2026-12-25"},
		{"к пятнице", "2026-12-25"},
		{"завтра", "2026-12-21"},
		{"сегодня", "2026-12-20"},
		{"через 3 дня", "2026-12-23"},
		{"к концу недели", "2026-12-20"},
		{"к концу месяца", "2026-12-31"},
		{"следующая пятница", "2026-12-25"},
		{"когда-нибудь", ""},
		{"24 декабря", "2026-12-24"},
		{"5 января", "2027-01-05"},
	}
	for _, c := range cases {
		got, ok := parseDeadline(c.in, now)
		if c.want == "" {
			if ok {
				t.Errorf("%q: expected no date, got %s", c.in, got.Format("2006-01-02"))
			}
			continue
		}
		if !ok {
			t.Errorf("%q: expected %s", c.in, c.want)
			continue
		}
		if got.Format("2006-01-02") != c.want {
			t.Errorf("%q: got %s, want %s", c.in, got.Format("2006-01-02"), c.want)
		}
	}
}

func TestCollapseDuplicateTasks(t *testing.T) {
	tasks := collapseDuplicateTasks([]Task{
		{Description: "Начать тестирование", Assignee: "Илья", Deadline: "в понедельник", DeadlineDate: "2026-12-28"},
		{Description: "Провести тестирование"},
		{Description: "Завершить мобильную версию", Assignee: "Илья"},
	})
	if len(tasks) != 2 {
		t.Fatalf("got %d tasks: %+v", len(tasks), tasks)
	}
	if tasks[0].Description != "Провести тестирование" || tasks[0].Assignee != "Илья" || tasks[0].DeadlineDate != "2026-12-28" {
		t.Fatalf("merged testing task: %+v", tasks[0])
	}
}

func TestSortTasksByDate(t *testing.T) {
	tasks := []Task{
		{Description: "без срока"},
		{Description: "позже", DeadlineDate: "2026-12-31"},
		{Description: "раньше", DeadlineDate: "2026-12-21"},
		{Description: "тоже 21", DeadlineDate: "2026-12-21"},
	}
	sortTasksByDate(tasks)
	got := []string{tasks[0].Description, tasks[1].Description, tasks[2].Description, tasks[3].Description}
	want := []string{"раньше", "тоже 21", "позже", "без срока"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestExtractJSONObject(t *testing.T) {
	got := extractJSONObject("```json\n{\"summary\":\"ok\",\"tasks\":[]}\n```")
	if got != `{"summary":"ok","tasks":[]}` {
		t.Fatalf("got %s", got)
	}
}

func TestRoomierPayload(t *testing.T) {
	got := roomierPayload(openAIRequest{MaxTokens: 2048, ReasoningEffort: "medium"})
	if got.MaxTokens != 4096 || got.ReasoningEffort != "low" {
		t.Fatalf("got %+v", got)
	}
}

func TestRetryDelay(t *testing.T) {
	err := fmt.Errorf("provider returned 429 Too Many Requests: Please try again in 19.702499999s.")
	got := retryDelay(err)
	if got < 20*time.Second || got > 21*time.Second {
		t.Fatalf("got %s", got)
	}
}

func TestTaskUnmarshalBoolDeadline(t *testing.T) {
	var task Task
	if err := json.Unmarshal([]byte(`{"description":"Проверить логи","deadline":false,"assignee":null}`), &task); err != nil {
		t.Fatal(err)
	}
	if task.Deadline != "" || task.Assignee != "" {
		t.Fatalf("got deadline=%q assignee=%q", task.Deadline, task.Assignee)
	}
}

func TestParseDeadlinePastDayThisYear(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	got, ok := parseDeadline("24 декабря", now)
	if !ok || got.Format("2006-01-02") != "2026-12-24" {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestParseDeadlineWeekdayDateConflict(t *testing.T) {
	meeting := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) // Tuesday
	cases := []struct {
		in   string
		want string
	}{
		{"к пятнице, 25 декабря", "2026-12-25"},
		{"до четверга, 24 декабря", "2026-12-24"},
		{"в понедельник, 23 декабря", "2026-12-28"},
	}
	for _, c := range cases {
		got, ok := parseDeadline(c.in, meeting)
		if !ok || got.Format("2006-01-02") != c.want {
			t.Errorf("%q: got %v %v, want %s", c.in, got, ok, c.want)
		}
	}
}

func TestReferenceDate(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	got := referenceDate("Встреча команды продукта — 22 декабря\nАнна: привет", now)
	if got.Format("2006-01-02") != "2026-12-22" {
		t.Fatalf("got %s", got.Format("2006-01-02"))
	}
	got = referenceDate("Иван: сделаем к пятнице", now)
	if got.Format("2006-01-02") != "2026-12-25" {
		t.Fatalf("weekday should not become meeting date, got %s", got.Format("2006-01-02"))
	}
}

func TestNormalizeTaskDates(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tasks := []Task{
		{Description: "a", Deadline: "пятница"},
		{Description: "b", Deadline: "25.12", DeadlineDate: "not-a-date"},
		{Description: "c", DeadlineDate: "2026-12-22"},
		{Description: "d", Deadline: "к пятнице", DeadlineDate: "2026-12-24"},
	}
	normalizeTaskDates(tasks, "", now)
	if tasks[0].DeadlineDate != "2026-12-25" {
		t.Errorf("friday: %s", tasks[0].DeadlineDate)
	}
	if tasks[1].DeadlineDate != "2026-12-25" {
		t.Errorf("25.12: %s", tasks[1].DeadlineDate)
	}
	if tasks[2].DeadlineDate != "2026-12-22" {
		t.Errorf("iso kept: %s", tasks[2].DeadlineDate)
	}
	if tasks[3].DeadlineDate != "2026-12-25" {
		t.Errorf("friday phrase wins over wrong iso: %s", tasks[3].DeadlineDate)
	}
}

func TestNormalizeTaskDatesFromTranscript(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) // Saturday after the named dates
	transcript := `Анна: Обсудим запуск новой страницы регистрации. Сейчас готово примерно 80% макета.
Илья: Я закончу мобильную версию к пятнице, 25 декабря.
Мария: Хорошо. Я проверю тексты и отправлю правки до четверга, 24 декабря.
Анна: После этого нужно провести тестирование.
Илья: Начну в понедельник, когда будут готовы макет и тексты.
Анна: Договорились. На следующей встрече посмотрим результаты.`
	tasks := []Task{
		{Description: "Завершить мобильную версию", Deadline: "к пятнице", DeadlineDate: "2027-01-01"},
		{Description: "Проверить тексты и отправить правки", Deadline: "до четверга", DeadlineDate: "2026-12-31"},
		{Description: "Провести тестирование", Deadline: "в понедельник"},
	}
	normalizeTaskDates(tasks, transcript, now)
	if tasks[0].DeadlineDate != "2026-12-25" {
		t.Errorf("friday from transcript: %s", tasks[0].DeadlineDate)
	}
	if tasks[1].DeadlineDate != "2026-12-24" {
		t.Errorf("thursday from transcript: %s", tasks[1].DeadlineDate)
	}
	if tasks[2].DeadlineDate != "2026-12-28" {
		t.Errorf("monday after ready dates: %s", tasks[2].DeadlineDate)
	}
}
