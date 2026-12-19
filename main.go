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
	"strings"
	"time"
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
	Description string `json:"description"`
	Assignee    string `json:"assignee,omitempty"`
	Deadline    string `json:"deadline,omitempty"`
}

type openAIRequest struct {
	Model          string            `json:"model"`
	Messages       []message         `json:"messages"`
	Temperature    float64           `json:"temperature"`
	ResponseFormat map[string]string `json:"response_format"`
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
	prompt := `Подготовь краткое резюме встречи и список конкретных задач. Используй только сведения из расшифровки. Не придумывай ответственных и сроки: указывай их только если они прямо названы. Если задач не обсуждали, верни пустой массив tasks. Верни строго JSON с полями summary (строка) и tasks (массив объектов description, assignee, deadline). Пиши по-русски.`
	body, err := json.Marshal(openAIRequest{Model: model, Temperature: 0.2, ResponseFormat: map[string]string{"type": "json_object"}, Messages: []message{{"system", prompt}, {"user", transcript}}})
	if err != nil {
		return response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 85 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return response{}, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return response{}, fmt.Errorf("provider returned %s", res.Status)
	}
	var envelope openAIResponse
	if err = json.Unmarshal(data, &envelope); err != nil {
		return response{}, err
	}
	if len(envelope.Choices) == 0 {
		return response{}, errors.New("empty model response")
	}
	var out response
	if err = json.Unmarshal([]byte(envelope.Choices[0].Message.Content), &out); err != nil {
		return response{}, err
	}
	if strings.TrimSpace(out.Summary) == "" {
		return response{}, errors.New("model returned no summary")
	}
	if out.Tasks == nil {
		out.Tasks = []Task{}
	}
	return out, nil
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
