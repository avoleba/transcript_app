import { parseISODate } from "./dates.js";

export function downloadTextFile(filename, content, mime) {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function meetingFilename(prefix, extension) {
  const stamp = new Date().toISOString().slice(0, 10);
  return `${prefix}-${stamp}.${extension}`;
}

export function buildSummaryText(summary, tasks) {
  const dated = [];
  const undated = [];
  for (const task of tasks || []) {
    if (parseISODate(task.deadline_date)) dated.push(task);
    else undated.push(task);
  }

  const lines = ["Итоги встречи", "", "Резюме", summary || "—", ""];
  if (!dated.length && !undated.length) {
    lines.push("Задачи", "Задач не обсуждали.", "");
    return lines.join("\n");
  }
  if (dated.length) {
    lines.push("Задачи");
    for (const task of dated) lines.push(formatTaskLine(task));
    lines.push("");
  }
  if (undated.length) {
    lines.push("Без срока");
    for (const task of undated) lines.push(formatTaskLine(task));
    lines.push("");
  }
  return lines.join("\n");
}

export function buildCalendarICS(summary, tasks) {
  const dated = (tasks || []).filter((task) => parseISODate(task.deadline_date));
  const stamp = formatICSTimestamp(new Date());
  const lines = [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//transcript-app//meeting tasks//RU",
    "CALSCALE:GREGORIAN",
    "METHOD:PUBLISH",
    foldICSLine(`X-WR-CALNAME:${escapeICS("Задачи встречи")}`),
  ];

  dated.forEach((task, index) => {
    const start = task.deadline_date.replace(/-/g, "");
    const endDate = parseISODate(task.deadline_date);
    endDate.setDate(endDate.getDate() + 1);
    const end = [
      endDate.getFullYear(),
      String(endDate.getMonth() + 1).padStart(2, "0"),
      String(endDate.getDate()).padStart(2, "0"),
    ].join("");
    const uid = `${task.id || `task-${index}`}@transcript-app`;
    const description = [
      task.assignee ? `Исполнитель: ${task.assignee}` : "",
      task.deadline ? `Срок: ${task.deadline}` : "",
      summary ? `Резюме встречи: ${summary}` : "",
    ]
      .filter(Boolean)
      .join("\n");

    lines.push(
      "BEGIN:VEVENT",
      `UID:${escapeICS(uid)}`,
      `DTSTAMP:${stamp}`,
      `DTSTART;VALUE=DATE:${start}`,
      `DTEND;VALUE=DATE:${end}`,
      foldICSLine(`SUMMARY:${escapeICS(task.description || "Задача")}`),
      foldICSLine(`DESCRIPTION:${escapeICS(description)}`),
      "END:VEVENT",
    );
  });

  lines.push("END:VCALENDAR");
  return `${lines.join("\r\n")}\r\n`;
}

export function googleCalendarImportURL() {
  return "https://calendar.google.com/calendar/r/settings/export";
}

function formatTaskLine(task) {
  const parts = [task.description || "Задача"];
  if (task.assignee) parts.push(task.assignee);
  if (task.deadline_date) parts.push(task.deadline_date);
  else if (task.deadline) parts.push(task.deadline);
  return `- ${parts.join(" — ")}`;
}

function escapeICS(value) {
  return String(value || "")
    .replace(/\\/g, "\\\\")
    .replace(/\n/g, "\\n")
    .replace(/,/g, "\\,")
    .replace(/;/g, "\\;");
}

function foldICSLine(line) {
  if (line.length <= 75) return line;
  const chunks = [line.slice(0, 75)];
  let rest = line.slice(75);
  while (rest.length) {
    chunks.push(` ${rest.slice(0, 74)}`);
    rest = rest.slice(74);
  }
  return chunks.join("\r\n");
}

function formatICSTimestamp(date) {
  return date.toISOString().replace(/[-:]/g, "").replace(/\.\d{3}Z$/, "Z");
}
