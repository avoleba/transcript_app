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

func TestNormalizeTaskDates(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tasks := []Task{
		{Description: "a", Deadline: "пятница"},
		{Description: "b", Deadline: "25.12", DeadlineDate: "not-a-date"},
		{Description: "c", DeadlineDate: "2026-12-22"},
		{Description: "d", Deadline: "к пятнице", DeadlineDate: "2026-12-24"},
	}
	normalizeTaskDates(tasks, now)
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
