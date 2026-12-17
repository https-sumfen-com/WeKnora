// Package skillbridge carries a download-only HTTP proxy over Docker exec
// stdin/stdout. The sandbox keeps network=none: no routed egress, DNS, bridge,
// published port or host socket is needed for dependency resolution.
package skillbridge

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
)

const MaxBodyBytes int64 = 128 << 20

type Request struct {
	Ready  bool   `json:"ready,omitempty"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
}
type response struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
}

type Fetcher interface {
	Fetch(context.Context, Request) (*http.Response, error)
}

// Controller handles only typed requests. It never receives a complete skill,
// command, browser header, credential or caller-supplied outbound host.
func Controller(ctx context.Context, input io.Reader, output io.Writer, fetcher Fetcher, ready chan<- struct{}) error {
	r := bufio.NewReader(input)
	first := true
	for {
		line, err := readLine(r)
		if err != nil {
			return err
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			return errors.New("invalid dependency bridge request")
		}
		if first {
			if !req.Ready || req.Method != "" || req.Path != "" {
				return errors.New("missing dependency bridge handshake")
			}
			first = false
			if ready != nil {
				close(ready)
			}
			continue
		}
		if req.Ready || (req.Method != http.MethodGet && req.Method != http.MethodHead) || len(req.Path) > 2048 {
			return errors.New("unsupported dependency bridge request")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		resp, fetchErr := fetcher.Fetch(ctx, req)
		if fetchErr != nil {
			if resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
			resp = &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(&emptyReader{})}
		}
		if resp == nil || resp.Body == nil {
			return errors.New("invalid dependency response")
		}
		header, err := json.Marshal(response{Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type")})
		if err != nil {
			resp.Body.Close()
			return err
		}
		if _, err = output.Write(append(header, '\n')); err != nil {
			resp.Body.Close()
			return err
		}
		var total int64
		buffer := make([]byte, 32<<10)
		for req.Method != http.MethodHead {
			n, readErr := resp.Body.Read(buffer)
			if n > 0 {
				total += int64(n)
				if total > MaxBodyBytes {
					resp.Body.Close()
					return errors.New("dependency bridge response too large")
				}
				if err := writeChunk(output, buffer[:n]); err != nil {
					resp.Body.Close()
					return err
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				resp.Body.Close()
				return readErr
			}
		}
		resp.Body.Close()
		if err := writeChunk(output, nil); err != nil {
			return err
		}
	}
}

type emptyReader struct{}

func (*emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

func readLine(r *bufio.Reader) ([]byte, error) {
	line, prefix, err := r.ReadLine()
	if err != nil {
		return nil, err
	}
	if prefix || len(line) > 4096 {
		return nil, errors.New("dependency bridge line too large")
	}
	return line, nil
}
func writeChunk(w io.Writer, data []byte) error {
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	if _, err := w.Write(size[:]); err != nil {
		return err
	}
	if len(data) > 0 {
		_, err := w.Write(data)
		return err
	}
	return nil
}

// Proxy is deliberately usable only inside the dependency-only container.
// Runtime containers never receive this binary or its exec stream.
type Proxy struct {
	mu     sync.Mutex
	input  *bufio.Reader
	output io.Writer
	broken bool
}

func NewProxy(input io.Reader, output io.Writer) *Proxy {
	return &Proxy{input: bufio.NewReader(input), output: output}
}
func (p *Proxy) Ready() error { _, err := p.output.Write([]byte("{\"ready\":true}\n")); return err }
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.ContentLength > 0 || len(r.TransferEncoding) > 0 || r.Header.Get("Upgrade") != "" || r.URL.IsAbs() || len(r.URL.RequestURI()) > 2048 {
		http.Error(w, "unsupported download request", http.StatusMethodNotAllowed)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.broken {
		http.Error(w, "download bridge unavailable", http.StatusBadGateway)
		return
	}
	body, err := json.Marshal(Request{Method: r.Method, Path: r.URL.RequestURI()})
	if err != nil {
		http.Error(w, "invalid download request", 400)
		return
	}
	if _, err = p.output.Write(append(body, '\n')); err != nil {
		p.broken = true
		http.Error(w, "download bridge unavailable", 502)
		return
	}
	line, err := readLine(p.input)
	if err != nil {
		p.broken = true
		http.Error(w, "download bridge unavailable", 502)
		return
	}
	var result response
	if json.Unmarshal(line, &result) != nil || result.Status < 200 || result.Status > 599 {
		p.broken = true
		http.Error(w, "invalid download response", 502)
		return
	}
	if result.ContentType != "" {
		w.Header().Set("Content-Type", result.ContentType)
	}
	// This endpoint serves public package data only, inside a private task
	// container. npm must cache tarballs here for the following offline stage;
	// no-store silently makes a successful download unusable to npm ci.
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(result.Status)
	var total int64
	for {
		var size [4]byte
		if _, err := io.ReadFull(p.input, size[:]); err != nil {
			p.broken = true
			panic(http.ErrAbortHandler)
		}
		n := int64(binary.BigEndian.Uint32(size[:]))
		if n == 0 {
			return
		}
		total += n
		if n > 32<<10 || total > MaxBodyBytes || r.Method == http.MethodHead {
			p.broken = true
			panic(http.ErrAbortHandler)
		}
		if _, err := io.CopyN(w, p.input, n); err != nil {
			p.broken = true
			panic(http.ErrAbortHandler)
		}
	}
}
