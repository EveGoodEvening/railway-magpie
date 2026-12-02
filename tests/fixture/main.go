// The fixture is a test-only OpenAI-compatible provider. It will not route or
// record incoming credentials; it compares one synthetic token and counts hits.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const token = "fixture-provider-credential-9931"
const hookToken = "fixture-native-update-token-2026"
const nextVersion = "0.1.999999"

type counts struct{ Accepted, Denied, Started, Finished, Canceled, FeedCalls, HookCalls, VerifiedHookCalls int }

type provider struct {
	mu sync.Mutex
	counts
	pending map[string]chan struct{}
}

func (p *provider) completion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer "+token {
		p.mu.Lock()
		p.Denied++
		p.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"message":"fixture credential rejected","type":"invalid_request_error"}}`)
		return
	}
	var request struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&request) != nil || request.Model != "contract-model" || len(request.Messages) == 0 {
		http.Error(w, "fixture request invalid", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.Accepted++
	p.mu.Unlock()
	if !request.Stream {
		io.WriteString(w, `{"id":"fixture-completion","object":"chat.completion","created":1,"model":"contract-model","choices":[{"index":0,"message":{"role":"assistant","content":"fixture-authenticated-answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17,"completion_tokens":9,"total_tokens":26}}`)
		return
	}
	name := request.Messages[0].Content
	release := make(chan struct{})
	p.mu.Lock()
	p.pending[name] = release
	p.Started++
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, name); p.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "data: {\"id\":\"fixture-stream\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"contract-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture-first-chunk\"}}]}\n\n")
	w.(http.Flusher).Flush()
	select {
	case <-r.Context().Done():
		p.mu.Lock()
		p.Canceled++
		p.mu.Unlock()
	case <-release:
		io.WriteString(w, "data: {\"id\":\"fixture-stream\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"contract-model\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"fixture-final-chunk\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":17,\"completion_tokens\":9,\"total_tokens\":26}}\n\ndata: [DONE]\n\n")
		p.mu.Lock()
		p.Finished++
		p.mu.Unlock()
	}
}

func (p *provider) release(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	name := r.PathValue("name")
	if c := p.pending[name]; c != nil {
		close(c)
		delete(p.pending, name)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (p *provider) stats(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	snapshot := p.counts
	p.mu.Unlock()
	json.NewEncoder(w).Encode(snapshot)
}

func control(args []string) int {
	client := &http.Client{Timeout: time.Second}
	switch {
	case len(args) == 1 && args[0] == "events":
		r, err := client.Get("http://127.0.0.1:8081/events")
		if err != nil {
			return 1
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			return 1
		}
		_, err = io.Copy(os.Stdout, r.Body)
		if err != nil {
			return 1
		}
	case len(args) == 2 && args[0] == "release":
		r, err := client.Post("http://127.0.0.1:8081/release/"+args[1], "text/plain", nil)
		if err != nil {
			return 1
		}
		r.Body.Close()
		if r.StatusCode != 204 {
			return 1
		}
	case len(args) == 2 && args[0] == "assert-closed":
		if !strings.HasSuffix(args[1], ":3425") && !strings.HasSuffix(args[1], ":3430") {
			return 1
		}
		r, err := client.Get("http://" + args[1] + "/")
		if err == nil {
			r.Body.Close()
			return 1
		}
	default:
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "occupied" {
			os.Exit(control(os.Args[1:]))
		}
		go func() {
			gw := &http.Server{Addr: "127.0.0.1:3425", ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"name":"magpie","version":"0.1.5359","pid":%d,"serves":"serve"}`, os.Getpid())
			})}
			if gw.ListenAndServe() != nil {
				os.Exit(1)
			}
		}()
	}
	p := &provider{pending: make(map[string]chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", p.completion)
	mux.HandleFunc("GET /events", p.stats)
	mux.HandleFunc("POST /release/{name}", p.release)
	mux.HandleFunc("GET /contract-update-feed", func(w http.ResponseWriter, _ *http.Request) {
		p.mu.Lock()
		p.FeedCalls++
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"version":%q,"url":"http://127.0.0.1:8081/contract-release"}`, nextVersion)
	})
	mux.HandleFunc("POST /contract-hook", func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Version string }
		ok := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&payload) == nil &&
			payload.Version == nextVersion && r.Header.Get("Authorization") == "Bearer "+hookToken
		p.mu.Lock()
		p.HookCalls++
		if ok {
			p.VerifiedHookCalls++
		}
		p.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(204)
	})
	s := &http.Server{Addr: ":8081", Handler: mux, ReadHeaderTimeout: time.Second}
	if s.ListenAndServe() != nil {
		fmt.Fprintln(os.Stderr, "fixture listener failed")
		os.Exit(1)
	}
}
