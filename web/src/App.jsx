import { useMemo, useState } from "react";
import {
  MONTHS,
  WEEKDAYS,
  addMonths,
  formatLongDate,
  monthGrid,
  parseISODate,
  sameDay,
  startOfMonth,
  toISODate,
} from "./dates.js";

const PLACEHOLDER = "Иван: Давайте к пятнице подготовим отчёт.\nМария: Я возьму отчёт на себя.";

export default function App() {
  const [transcript, setTranscript] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState(null);

  async function onSubmit(event) {
    event.preventDefault();
    setError("");
    setResult(null);
    setLoading(true);
    try {
      const res = await fetch("/api/summarize", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ transcript }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "Что-то пошло не так. Попробуйте ещё раз.");
      setResult(data);
    } catch (err) {
      setError(
        err.message === "Failed to fetch"
          ? "Сервер недоступен. Проверьте, что он запущен."
          : err.message,
      );
    } finally {
      setLoading(false);
    }
  }

  return (
    <main>
      <h1>Итоги встречи</h1>
      <p className="subtitle">Вставьте расшифровку — получите резюме и календарь задач.</p>

      <form className="card" onSubmit={onSubmit}>
        <textarea
          value={transcript}
          onChange={(event) => setTranscript(event.target.value)}
          placeholder={PLACEHOLDER}
          required
        />
        <div className="actions">
          <button type="submit" disabled={loading}>
            Подвести итоги
          </button>
          {loading ? <span className="hint">Обрабатываем, это может занять до минуты…</span> : null}
        </div>
        {error ? <div className="error">{error}</div> : null}
      </form>

      {result ? <Results key={result.summary} data={result} /> : null}
    </main>
  );
}

function Results({ data }) {
  const tasks = data.tasks || [];
  const dated = tasks.filter((task) => parseISODate(task.deadline_date));
  const undated = tasks.filter((task) => !parseISODate(task.deadline_date));
  const initialMonth = useMemo(() => {
    const first = dated
      .map((task) => parseISODate(task.deadline_date))
      .sort((a, b) => a - b)[0];
    return startOfMonth(first || new Date());
  }, [data]);

  const [month, setMonth] = useState(initialMonth);
  const [selected, setSelected] = useState(() => {
    const first = dated
      .map((task) => parseISODate(task.deadline_date))
      .sort((a, b) => a - b)[0];
    return first || new Date();
  });

  const byDate = useMemo(() => {
    const map = new Map();
    for (const task of dated) {
      const key = task.deadline_date;
      if (!map.has(key)) map.set(key, []);
      map.get(key).push(task);
    }
    return map;
  }, [dated]);

  const selectedKey = toISODate(selected);
  const selectedTasks = byDate.get(selectedKey) || [];
  const today = new Date();

  return (
    <section className="results">
      <article className="card">
        <h2>Резюме</h2>
        <p className="summary">{data.summary}</p>
      </article>

      <article className="card calendar-card">
        <div className="calendar-head">
          <h2>Календарь задач</h2>
          <div className="month-nav">
            <button type="button" className="ghost" onClick={() => setMonth(addMonths(month, -1))} aria-label="Предыдущий месяц">
              ‹
            </button>
            <strong>
              {MONTHS[month.getMonth()]} {month.getFullYear()}
            </strong>
            <button type="button" className="ghost" onClick={() => setMonth(addMonths(month, 1))} aria-label="Следующий месяц">
              ›
            </button>
          </div>
        </div>

        {tasks.length === 0 ? (
          <p className="empty">Задач не обсуждали.</p>
        ) : (
          <>
            <div className="weekdays">
              {WEEKDAYS.map((day) => (
                <span key={day}>{day}</span>
              ))}
            </div>
            <div className="grid">
              {monthGrid(month).map((day) => {
                const key = toISODate(day);
                const dayTasks = byDate.get(key) || [];
                const outside = day.getMonth() !== month.getMonth();
                return (
                  <button
                    type="button"
                    key={key}
                    className={[
                      "day",
                      outside ? "outside" : "",
                      sameDay(day, today) ? "today" : "",
                      sameDay(day, selected) ? "selected" : "",
                      dayTasks.length ? "has-tasks" : "",
                    ]
                      .filter(Boolean)
                      .join(" ")}
                    onClick={() => {
                      setSelected(day);
                      if (outside) setMonth(startOfMonth(day));
                    }}
                    aria-label={
                      dayTasks.length
                        ? `${day.getDate()}, ${dayTasks.map((task) => task.description).join("; ")}`
                        : String(day.getDate())
                    }
                  >
                    <span className="day-num">{day.getDate()}</span>
                    <span className="day-tasks">
                      {dayTasks.slice(0, 3).map((task, index) => (
                        <em key={index} title={task.description}>{task.description}</em>
                      ))}
                      {dayTasks.length > 3 ? <em>+{dayTasks.length - 3}</em> : null}
                    </span>
                    {dayTasks.length ? <span className="day-count">{dayTasks.length}</span> : null}
                  </button>
                );
              })}
            </div>

            <div className="day-panel">
              <h3>{formatLongDate(selected)}</h3>
              {selectedTasks.length ? (
                <ul>
                  {selectedTasks.map((task, index) => (
                    <TaskItem key={index} task={task} />
                  ))}
                </ul>
              ) : (
                <p className="empty">На этот день задач нет.</p>
              )}
            </div>
          </>
        )}
      </article>

      {undated.length ? (
        <article className="card">
          <h2>Без срока</h2>
          <ul>
            {undated.map((task, index) => (
              <TaskItem key={index} task={task} />
            ))}
          </ul>
        </article>
      ) : null}
    </section>
  );
}

function TaskItem({ task }) {
  return (
    <li>
      <div>{task.description}</div>
      <div className="meta">
        {task.assignee ? <span className="tag">{task.assignee}</span> : null}
        {task.deadline ? <span className="tag">{task.deadline}</span> : null}
      </div>
    </li>
  );
}
