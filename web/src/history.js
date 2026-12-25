const STORAGE_KEY = "transcript-app-history";
const MAX_ITEMS = 20;
const MAX_BYTES = 3_500_000;

export function loadHistory() {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(isHistoryEntry).map(normalizeEntry);
  } catch {
    return [];
  }
}

export function saveHistory(items) {
  let next = items.slice(0, MAX_ITEMS);
  while (next.length) {
    const payload = JSON.stringify(next);
    if (payload.length <= MAX_BYTES) {
      try {
        localStorage.setItem(STORAGE_KEY, payload);
        return next;
      } catch {
        next = next.slice(0, -1);
        continue;
      }
    }
    next = next.slice(0, -1);
  }
  try {
    localStorage.removeItem(STORAGE_KEY);
  } catch {
    // Ignore storage access errors: the current session can still keep history in memory.
  }
  return [];
}

export function makeHistoryEntry({ transcript, fileName, summary, tasks }) {
  return {
    id: createId(),
    createdAt: new Date().toISOString(),
    transcript: transcript || "",
    fileName: fileName || "",
    summary: summary || "",
    tasks: Array.isArray(tasks) ? tasks : [],
  };
}

export function formatHistoryTime(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString("ru-RU", {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function historyPreview(entry) {
  const text = (entry.summary || entry.transcript || "").replace(/\s+/g, " ").trim();
  if (!text) return "Без резюме";
  return text.length > 140 ? `${text.slice(0, 139).trim()}…` : text;
}

export function historyTaskLabel(tasks) {
  const count = Array.isArray(tasks) ? tasks.length : 0;
  if (count === 0) return "без задач";
  const mod10 = count % 10;
  const mod100 = count % 100;
  if (mod10 === 1 && mod100 !== 11) return `${count} задача`;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return `${count} задачи`;
  return `${count} задач`;
}

function isHistoryEntry(value) {
  return Boolean(value && typeof value === "object" && value.id && value.createdAt);
}

function normalizeEntry(entry) {
  return {
    id: String(entry.id),
    createdAt: String(entry.createdAt),
    transcript: typeof entry.transcript === "string" ? entry.transcript : "",
    fileName: typeof entry.fileName === "string" ? entry.fileName : "",
    summary: typeof entry.summary === "string" ? entry.summary : "",
    tasks: Array.isArray(entry.tasks) ? entry.tasks : [],
  };
}

function createId() {
  if (globalThis.crypto && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `hist-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}
