# Meeting Notes API

Небольшой HTTP-сервис на Go: принимает расшифровку встречи и возвращает краткое резюме с задачами.

## Запуск

Нужен Go 1.22+ и ключ любого OpenAI-совместимого API. По умолчанию используется [Groq](https://console.groq.com/keys) — у него есть бесплатный тариф.

```sh
export LLM_API_KEY="..."
# Необязательно: модель (по умолчанию openai/gpt-oss-120b)
export LLM_MODEL="openai/gpt-oss-120b"
# Необязательно: другой провайдер (по умолчанию https://api.groq.com/openai/v1)
export LLM_BASE_URL="https://api.groq.com/openai/v1"
go run .
```

Сервис слушает `:8080`; адрес можно изменить через `ADDR`. Веб-интерфейс открывается по адресу http://localhost:8080/.

## API

`POST /api/summarize`, JSON: `{"transcript":"..."}`. Успешный ответ:

```json
{"summary":"...","tasks":[{"description":"Подготовить макет","assignee":"Аня","deadline":"пятница","deadline_date":"2026-12-25"}]}
```

`assignee` и `deadline` опускаются, если их не назвали. `deadline_date` — срок в формате `YYYY-MM-DD`, если его удалось определить. Задачи отсортированы по сроку: сначала ближайшие, без даты — в конце. Если задач нет, `tasks` — пустой массив. Пустая расшифровка возвращает `400` с полем `error`. Лимит тела запроса — 1 МБ.

Проверка доступности: `GET /health`.
