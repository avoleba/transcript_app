import { useMemo, useRef, useState } from "react";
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
const MAX_FILE_BYTES = 1_000_000;
const TEXT_EXTENSIONS = [".txt", ".md", ".markdown", ".vtt", ".srt", ".csv"];

export default function App() {
  const [transcript, setTranscript] = useState("");
  const [fileName, setFileName] = useState("");
  const [dragging, setDragging] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState(null);
  const fileInputRef = useRef(null);

  async function loadFile(file) {
    if (!file) return;
    setError("");
    if (!isSupportedTranscriptFile(file)) {
      setError("Нужен текстовый файл: TXT, MD, VTT, SRT или CSV.");
      return;
    }
    if (file.size > MAX_FILE_BYTES) {
      setError("Файл слишком большой. Максимум 1 МБ.");
      return;
    }
    try {
      const raw = await file.text();
      if (raw.includes("\u0000")) {
        setError("Нужен текстовый файл: TXT, MD, VTT, SRT или CSV.");
        return;
      }
      const text = normalizeTranscript(file.name, raw);
      if (!text.trim()) {
        setError("В файле нет текста.");
        return;
      }
      setTranscript(text);
      setFileName(file.name);
    } catch {
      setError("Не удалось прочитать файл. Попробуйте другой.");
    }
  }

  function onFileChange(event) {
    const file = event.target.files && event.target.files[0];
    event.target.value = "";
    loadFile(file);
  }

  function onDrop(event) {
    event.preventDefault();
    setDragging(false);
    const file = event.dataTransfer.files && event.dataTransfer.files[0];
    loadFile(file);
  }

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
      <p className="subtitle">Вставьте расшифровку или загрузите файл — получите резюме и календарь задач.</p>

      <form
        className={dragging ? "card drop-target" : "card"}
        onSubmit={onSubmit}
        onDragEnter={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragOver={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragLeave={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) setDragging(false);
        }}
        onDrop={onDrop}
      >
        <textarea
          value={transcript}
          onChange={(event) => {
            setTranscript(event.target.value);
            if (fileName) setFileName("");
            if (error) setError("");
          }}
          placeholder={PLACEHOLDER}
          required
        />
        <div className="upload-row">
          <input
            ref={fileInputRef}
            className="file-input"
            type="file"
            accept=".txt,.md,.markdown,.vtt,.srt,.csv,text/plain,text/markdown,text/vtt"
            tabIndex={-1}
            aria-hidden="true"
            onChange={onFileChange}
          />
          <button
            type="button"
            className="secondary"
            onClick={() => fileInputRef.current && fileInputRef.current.click()}
            disabled={loading}
          >
            Загрузить файл
          </button>
          <span className="hint">
            {fileName ? `Загружен файл: ${fileName}` : "TXT, MD, VTT, SRT или CSV, до 1 МБ. Можно перетащить файл сюда."}
          </span>
        </div>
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

function isSupportedTranscriptFile(file) {
  const name = (file.name || "").toLowerCase();
  if (TEXT_EXTENSIONS.some((ext) => name.endsWith(ext))) return true;
  return (file.type || "").startsWith("text/");
}

function normalizeTranscript(name, text) {
  const cleaned = text.replace(/^\uFEFF/, "").replace(/\r\n/g, "\n");
  const lower = name.toLowerCase();
  if (lower.endsWith(".vtt") || lower.endsWith(".srt")) return stripCaptions(cleaned);
  return cleaned;
}

function stripCaptions(text) {
  return text
    .split("\n")
    .filter((line) => {
      const trimmed = line.trim();
      if (!trimmed) return true;
      if (/^WEBVTT\b/i.test(trimmed)) return false;
      if (/^(NOTE|STYLE|REGION)\b/i.test(trimmed)) return false;
      if (/^\d+$/.test(trimmed)) return false;
      if (/^\d{1,2}:\d{2}(?::\d{2})?[.,]\d{3}\s+-->\s+\d{1,2}:\d{2}(?::\d{2})?[.,]\d{3}/.test(trimmed)) {
        return false;
      }
      return true;
    })
    .map((line) => {
      const voice = line.match(/^<v(?:\.[^>\s]+)?\s+([^>]+)>(.*)$/i);
      if (voice) return `${voice[1].trim()}: ${voice[2].replace(/<\/?[^>]+>/g, "").trim()}`;
      return line.replace(/<\/?[^>]+>/g, "");
    })
    .join("\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}
