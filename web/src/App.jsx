import { useMemo, useRef, useState } from "react";
import {
  MONTHS,
  WEEKDAYS,
  addMonths,
  formatLongDate,
  formatShortDate,
  monthGrid,
  parseISODate,
  sameDay,
  startOfMonth,
  toISODate,
} from "./dates.js";
import {
  formatHistoryTime,
  historyPreview,
  historyTaskLabel,
  loadHistory,
  makeHistoryEntry,
  saveHistory,
} from "./history.js";
import {
  buildCalendarICS,
  buildSummaryText,
  downloadTextFile,
  googleCalendarImportURL,
  meetingFilename,
} from "./export.js";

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
  const [history, setHistory] = useState(() => loadHistory());
  const [activeHistoryId, setActiveHistoryId] = useState(null);
  const fileInputRef = useRef(null);

  function updateHistory(updater) {
    setHistory((current) => {
      const next = saveHistory(updater(current));
      return next;
    });
  }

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
      const entry = makeHistoryEntry({
        transcript,
        fileName,
        summary: data.summary,
        tasks: data.tasks || [],
      });
      updateHistory((current) => [entry, ...current.filter((item) => item.id !== entry.id)]);
      setActiveHistoryId(entry.id);
      setResult({ summary: entry.summary, tasks: entry.tasks });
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
      <header className="hero">
        <p className="eyebrow">После встречи</p>
        <h1>Итоги встречи</h1>
        <p className="subtitle">Вставьте расшифровку или загрузите файл — получите резюме и календарь задач.</p>
      </header>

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

      {history.length ? (
        <History
          items={history}
          activeId={activeHistoryId}
          onOpen={(entry) => {
            setTranscript(entry.transcript);
            setFileName(entry.fileName);
            setError("");
            setActiveHistoryId(entry.id);
            setResult({ summary: entry.summary, tasks: entry.tasks });
          }}
          onDelete={(id) => {
            updateHistory((current) => current.filter((item) => item.id !== id));
            if (activeHistoryId === id) setActiveHistoryId(null);
          }}
          onClear={() => {
            updateHistory(() => []);
            setActiveHistoryId(null);
          }}
        />
      ) : null}

      {result ? (
        <Results
          key={activeHistoryId || result.summary}
          data={result}
          onTasksChange={(tasks) => {
            setResult((current) => (current ? { ...current, tasks } : current));
            if (!activeHistoryId) return;
            updateHistory((current) =>
              current.map((item) => (item.id === activeHistoryId ? { ...item, tasks } : item)),
            );
          }}
        />
      ) : null}
    </main>
  );
}

function History({ items, activeId, onOpen, onDelete, onClear }) {
  return (
    <article className="card history-card">
      <div className="history-head">
        <h2>История запросов</h2>
        <button type="button" className="ghost history-clear" onClick={onClear}>
          Очистить
        </button>
      </div>
      <ul className="history-list">
        {items.map((entry) => (
          <li key={entry.id} className={entry.id === activeId ? "history-item active" : "history-item"}>
            <button type="button" className="history-open" onClick={() => onOpen(entry)}>
              <span className="history-meta">
                <strong>{formatHistoryTime(entry.createdAt)}</strong>
                <span>{historyTaskLabel(entry.tasks)}</span>
                {entry.fileName ? <span>{entry.fileName}</span> : null}
              </span>
              <span className="history-preview">{historyPreview(entry)}</span>
            </button>
            <button
              type="button"
              className="ghost history-delete"
              aria-label="Удалить из истории"
              onClick={() => onDelete(entry.id)}
            >
              ×
            </button>
          </li>
        ))}
      </ul>
    </article>
  );
}

function Results({ data, onTasksChange }) {
  const [tasks, setTasks] = useState(() =>
    (data.tasks || []).map((task, index) => ({ ...task, id: task.id || `task-${index}` })),
  );
  const dated = tasks.filter((task) => parseISODate(task.deadline_date));
  const undated = tasks.filter((task) => !parseISODate(task.deadline_date));
  const showCalendar = useMemo(
    () => (data.tasks || []).some((task) => parseISODate(task.deadline_date)),
    [data],
  );
  const initialMonth = useMemo(() => {
    const first = (data.tasks || [])
      .map((task) => parseISODate(task.deadline_date))
      .filter(Boolean)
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
  const [drag, setDrag] = useState(null);
  const dragRef = useRef(null);
  const skipClickRef = useRef(false);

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
  const draggedTask = drag ? tasks.find((task) => task.id === drag.id) : null;
  const [exportHint, setExportHint] = useState("");

  function downloadSummary() {
    downloadTextFile(
      meetingFilename("itogi-vstrechi", "txt"),
      buildSummaryText(data.summary, tasks),
      "text/plain;charset=utf-8",
    );
    setExportHint("Резюме скачано.");
  }

  function downloadCalendar() {
    downloadTextFile(
      meetingFilename("kalendar-zadach", "ics"),
      buildCalendarICS(data.summary, tasks),
      "text/calendar;charset=utf-8",
    );
    setExportHint("Календарь скачан. Его можно открыть в Google Календаре, Apple Calendar или Outlook.");
  }

  function exportToGoogleCalendar() {
    downloadCalendar();
    window.open(googleCalendarImportURL(), "_blank", "noopener,noreferrer");
    setExportHint("Файл календаря скачан. В Google Календаре откройте Настройки → Импорт и выберите этот файл.");
  }

  function moveTask(taskId, dateKey) {
    const next = tasks.map((task) => {
      if (task.id !== taskId) return task;
      if (!dateKey) {
        return { ...task, deadline: "", deadline_date: "" };
      }
      const date = parseISODate(dateKey);
      return {
        ...task,
        deadline: date ? formatShortDate(date) : task.deadline,
        deadline_date: dateKey,
      };
    });
    setTasks(next);
    if (onTasksChange) onTasksChange(next.map(serializeTask));
    if (dateKey) {
      const date = parseISODate(dateKey);
      if (date) {
        setSelected(date);
        setMonth(startOfMonth(date));
      }
    }
  }

  function dropTargetFromPoint(x, y) {
    const node = document.elementFromPoint(x, y);
    if (!node) return null;
    const day = node.closest("[data-date]");
    if (day) return day.getAttribute("data-date");
    if (node.closest("[data-undated]")) return "";
    return null;
  }

  function onTaskPointerDown(event, taskId) {
    if (event.button !== 0) return;
    event.preventDefault();
    event.stopPropagation();
    dragRef.current = {
      id: taskId,
      startX: event.clientX,
      startY: event.clientY,
      active: false,
    };
    window.addEventListener("pointermove", onTaskPointerMove);
    window.addEventListener("pointerup", onTaskPointerUp);
    window.addEventListener("pointercancel", onTaskPointerUp);
  }

  function onTaskPointerMove(event) {
    const state = dragRef.current;
    if (!state) return;
    const distance = Math.hypot(event.clientX - state.startX, event.clientY - state.startY);
    if (!state.active && distance < 6) return;
    state.active = true;
    skipClickRef.current = true;
    setDrag({
      id: state.id,
      x: event.clientX,
      y: event.clientY,
      overKey: dropTargetFromPoint(event.clientX, event.clientY),
    });
  }

  function onTaskPointerUp(event) {
    const state = dragRef.current;
    dragRef.current = null;
    window.removeEventListener("pointermove", onTaskPointerMove);
    window.removeEventListener("pointerup", onTaskPointerUp);
    window.removeEventListener("pointercancel", onTaskPointerUp);
    if (state && state.active) {
      const target = dropTargetFromPoint(event.clientX, event.clientY);
      if (target !== null) moveTask(state.id, target);
    }
    setDrag(null);
    window.setTimeout(() => {
      skipClickRef.current = false;
    }, 0);
  }

  function selectDay(day) {
    if (skipClickRef.current) return;
    setSelected(day);
    if (day.getMonth() !== month.getMonth() || day.getFullYear() !== month.getFullYear()) {
      setMonth(startOfMonth(day));
    }
  }

  return (
    <section className="results">
      <article className="card export-card">
        <h2>Скачать и экспортировать</h2>
        <div className="export-actions">
          <button type="button" className="secondary" onClick={downloadSummary}>
            Скачать резюме
          </button>
          <button type="button" className="secondary" onClick={downloadCalendar} disabled={!dated.length}>
            Скачать календарь
          </button>
          <button type="button" onClick={exportToGoogleCalendar} disabled={!dated.length}>
            В Google Календарь
          </button>
        </div>
        <p className="hint">
          {exportHint || "Календарь сохраняется в формате ICS: его можно импортировать в Google Календарь и другие календари."}
        </p>
      </article>

      <article className="card">
        <h2>Резюме</h2>
        <p className="summary">{data.summary}</p>
      </article>

      {showCalendar ? (
        <article className="card calendar-card">
          <div className="calendar-head">
            <div>
              <h2>Календарь задач</h2>
              <p className="hint">Перетащите задачу на другой день, чтобы сменить срок.</p>
            </div>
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
                <div
                  role="button"
                  tabIndex={0}
                  key={key}
                  data-date={key}
                  className={[
                    "day",
                    outside ? "outside" : "",
                    sameDay(day, today) ? "today" : "",
                    sameDay(day, selected) ? "selected" : "",
                    dayTasks.length ? "has-tasks" : "",
                    drag && drag.overKey === key ? "drop-hover" : "",
                  ]
                    .filter(Boolean)
                    .join(" ")}
                  onClick={() => selectDay(day)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      selectDay(day);
                    }
                  }}
                  aria-label={
                    dayTasks.length
                      ? `${day.getDate()}, ${dayTasks.map((task) => task.description).join("; ")}`
                      : String(day.getDate())
                  }
                >
                  <span className="day-num">{day.getDate()}</span>
                  <span className="day-tasks">
                    {dayTasks.slice(0, 3).map((task) => (
                      <em
                        key={task.id}
                        title={task.description}
                        className={drag && drag.id === task.id ? "dragging" : ""}
                        onPointerDown={(event) => onTaskPointerDown(event, task.id)}
                      >
                        {task.description}
                      </em>
                    ))}
                    {dayTasks.length > 3 ? <em>+{dayTasks.length - 3}</em> : null}
                  </span>
                  {dayTasks.length ? (
                    <span
                      className="day-count"
                      onPointerDown={(event) => {
                        if (dayTasks.length === 1) onTaskPointerDown(event, dayTasks[0].id);
                      }}
                    >
                      {dayTasks.length}
                    </span>
                  ) : null}
                </div>
              );
            })}
          </div>

          <div className="day-panel">
            <h3>{formatLongDate(selected)}</h3>
            {selectedTasks.length ? (
              <ul>
                {selectedTasks.map((task) => (
                  <TaskItem
                    key={task.id}
                    task={task}
                    dragging={drag && drag.id === task.id}
                    onPointerDown={(event) => onTaskPointerDown(event, task.id)}
                  />
                ))}
              </ul>
            ) : (
              <p className="empty">На этот день задач нет.</p>
            )}
          </div>
        </article>
      ) : tasks.length === 0 ? (
        <article className="card">
          <p className="empty">Задач не обсуждали.</p>
        </article>
      ) : null}

      {showCalendar || undated.length ? (
        <article
          className={drag && drag.overKey === "" ? "card drop-hover" : "card"}
          data-undated="true"
        >
          <h2>Без срока</h2>
          {undated.length ? (
            <ul>
              {undated.map((task) => (
                <TaskItem
                  key={task.id}
                  task={task}
                  dragging={drag && drag.id === task.id}
                  onPointerDown={(event) => onTaskPointerDown(event, task.id)}
                />
              ))}
            </ul>
          ) : (
            <p className="empty">Перетащите задачу сюда, чтобы убрать срок.</p>
          )}
        </article>
      ) : null}

      {draggedTask ? (
        <div className="drag-preview" style={{ left: drag.x + 12, top: drag.y + 12 }}>
          {draggedTask.description}
        </div>
      ) : null}
    </section>
  );
}

function serializeTask(task) {
  return {
    id: task.id,
    description: task.description,
    assignee: task.assignee || "",
    deadline: task.deadline || "",
    deadline_date: task.deadline_date || "",
  };
}

function TaskItem({ task, dragging, onPointerDown }) {
  return (
    <li
      className={dragging ? "task-draggable dragging" : "task-draggable"}
      onPointerDown={onPointerDown}
    >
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
