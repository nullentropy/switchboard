package hostd

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	relayMax     = 32 << 20
	relayTimeout = 5 * time.Minute
)

var errRelayHTTP = errors.New("malformed HTTP message")

func serveRelay(ln net.Listener, handle func(req HTTPReq, path string) HTTPRes) {
	var wait time.Duration
	for {
		c, err := ln.Accept()
		if err != nil {
			if t, ok := err.(interface{ Temporary() bool }); ok && t.Temporary() {
				wait = min(max(2*wait, 5*time.Millisecond), time.Second)
				time.Sleep(wait)
				continue
			}
			return
		}
		wait = 0
		go relayConn(c, handle)
	}
}

func relayConn(c net.Conn, handle func(req HTTPReq, path string) HTTPRes) {
	defer c.Close()
	br := bufio.NewReaderSize(c, 4096)
	bw := bufio.NewWriter(c)
	for {
		req, path, proto, keep, err := readRelayRequest(br, bw)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return
		}
		if err != nil {
			_ = writeRelayResponse(bw, "HTTP/1.1", false, HTTPRes{Status: 400, Type: "text/plain; charset=utf-8", Body: []byte("400 Bad Request")}, false)
			return
		}
		res := handle(req, path)
		if res.Status < 100 || res.Status > 999 {
			return
		}
		if writeRelayResponse(bw, proto, req.Method == "HEAD", res, keep) != nil || !keep {
			return
		}
	}
}

func readRelayRequest(br *bufio.Reader, bw *bufio.Writer) (req HTTPReq, path, proto string, keep bool, err error) {
	tp := textproto.NewReader(br)
	line, err := tp.ReadLine()
	if err != nil {
		return req, "", "", false, err
	}
	method, rest, ok1 := strings.Cut(line, " ")
	target, proto, ok2 := strings.Cut(rest, " ")
	if !ok1 || !ok2 || !httpToken(method) || (proto != "HTTP/1.1" && proto != "HTTP/1.0") {
		return req, "", "", false, errRelayHTTP
	}
	u, err := url.ParseRequestURI(target)
	if err != nil {
		return req, "", "", false, errRelayHTTP
	}
	h, err := tp.ReadMIMEHeader()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return req, "", "", false, err
	}
	conn := strings.ToLower(strings.Join(h.Values("Connection"), ","))
	if proto == "HTTP/1.1" {
		keep = !strings.Contains(conn, "close")
	} else {
		keep = strings.Contains(conn, "keep-alive")
	}
	if proto == "HTTP/1.1" && strings.EqualFold(h.Get("Expect"), "100-continue") && (h.Get("Transfer-Encoding") != "" || (h.Get("Content-Length") != "" && h.Get("Content-Length") != "0")) {
		_, _ = bw.WriteString("HTTP/1.1 100 Continue\r\n\r\n")
		if err := bw.Flush(); err != nil {
			return req, "", "", false, err
		}
	}
	body, whole, err := readHTTPBody(br, h, false)
	if errors.Is(err, errRelayHTTP) {
		return req, "", "", false, err
	}
	if err != nil || !whole {
		keep = false
	}
	req = HTTPReq{Method: method, Path: u.RequestURI(), Type: h.Get("Content-Type"), Accept: h.Get("Accept"), Body: body}
	return req, u.Path, proto, keep, nil
}

func writeRelayResponse(w *bufio.Writer, proto string, head bool, res HTTPRes, keep bool) error {
	put(w, proto, " ", strconv.Itoa(res.Status), " ", statusText(res.Status), "\r\n")
	if res.Type != "" {
		put(w, "Content-Type: ", strings.Map(noNewline, res.Type), "\r\n")
	}
	put(w, "Date: ", time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"), "\r\n")
	body := bodyAllowed(res.Status)
	if body {
		put(w, "Content-Length: ", strconv.Itoa(len(res.Body)), "\r\n")
	}
	if !keep {
		w.WriteString("Connection: close\r\n")
	} else if proto == "HTTP/1.0" {
		w.WriteString("Connection: keep-alive\r\n")
	}
	w.WriteString("\r\n")
	if body && !head {
		w.Write(res.Body)
	}
	return w.Flush()
}

func relayDo(target string, req HTTPReq) (HTTPRes, error) {
	u, err := url.Parse(target)
	if err != nil {
		return HTTPRes{}, err
	}
	if !httpToken(req.Method) || !headerValue(req.Type) || !headerValue(req.Accept) {
		return HTTPRes{}, errRelayHTTP
	}
	deadline := time.Now().Add(relayTimeout)
	c, err := net.DialTimeout("tcp", u.Host, min(relayTimeout, 30*time.Second))
	if err != nil {
		return HTTPRes{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(deadline)
	bw := bufio.NewWriter(c)
	put(bw, req.Method, " ", u.RequestURI(), " HTTP/1.1\r\nHost: ", u.Host, "\r\nUser-Agent: Go-http-client/1.1\r\n")
	if len(req.Body) > 0 || req.Method == "POST" || req.Method == "PUT" || req.Method == "PATCH" {
		put(bw, "Content-Length: ", strconv.Itoa(len(req.Body)), "\r\n")
	}
	if req.Accept != "" {
		put(bw, "Accept: ", req.Accept, "\r\n")
	}
	if req.Type != "" {
		put(bw, "Content-Type: ", req.Type, "\r\n")
	}
	bw.WriteString("Connection: close\r\n\r\n")
	bw.Write(req.Body)
	if err := bw.Flush(); err != nil {
		return HTTPRes{}, err
	}
	br := bufio.NewReaderSize(c, 4096)
	tp := textproto.NewReader(br)
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return HTTPRes{}, err
		}
		proto, rest, _ := strings.Cut(line, " ")
		code, _, _ := strings.Cut(rest, " ")
		status, err := strconv.Atoi(code)
		if !strings.HasPrefix(proto, "HTTP/") || len(code) != 3 || err != nil || status < 100 {
			return HTTPRes{}, errRelayHTTP
		}
		h, err := tp.ReadMIMEHeader()
		if err != nil {
			return HTTPRes{}, err
		}
		if status < 200 && status != 101 {
			continue
		}
		var body []byte
		if req.Method != "HEAD" && bodyAllowed(status) {
			if body, _, err = readHTTPBody(br, h, true); errors.Is(err, errRelayHTTP) {
				return HTTPRes{}, err
			}
		}
		return HTTPRes{Status: status, Type: h.Get("Content-Type"), Body: body}, nil
	}
}

func readHTTPBody(br *bufio.Reader, h textproto.MIMEHeader, toEOF bool) ([]byte, bool, error) {
	if te := h.Get("Transfer-Encoding"); te != "" {
		if !strings.EqualFold(te, "chunked") || len(h.Values("Transfer-Encoding")) > 1 {
			return nil, false, errRelayHTTP
		}
		return readChunked(br)
	}
	if cl := h.Values("Content-Length"); len(cl) > 0 {
		for _, v := range cl[1:] {
			if strings.TrimSpace(v) != strings.TrimSpace(cl[0]) {
				return nil, false, errRelayHTTP
			}
		}
		n, err := strconv.ParseInt(strings.TrimSpace(cl[0]), 10, 64)
		if err != nil || n < 0 {
			return nil, false, errRelayHTTP
		}
		body := make([]byte, min(n, relayMax))
		k, err := io.ReadFull(br, body)
		return body[:k], err == nil && n <= relayMax, err
	}
	if !toEOF {
		return nil, true, nil
	}
	body, err := io.ReadAll(io.LimitReader(br, relayMax))
	return body, false, err
}

func readChunked(br *bufio.Reader) ([]byte, bool, error) {
	var out []byte
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				err = errRelayHTTP
			}
			return out, false, err
		}
		size, _, _ := strings.Cut(string(line), ";")
		n, err := strconv.ParseUint(strings.TrimSpace(size), 16, 63)
		if err != nil {
			return out, false, errRelayHTTP
		}
		if n == 0 {
			if _, err := textproto.NewReader(br).ReadMIMEHeader(); err != nil {
				return out, false, err
			}
			return out, true, nil
		}
		take := min(int(n), relayMax-len(out))
		start := len(out)
		out = append(out, make([]byte, take)...)
		k, err := io.ReadFull(br, out[start:])
		out = out[:start+k]
		if err != nil {
			return out, false, err
		}
		if uint64(take) < n {
			return out, false, nil
		}
		var crlf [2]byte
		if _, err := io.ReadFull(br, crlf[:]); err != nil {
			return out, false, err
		}
		if crlf != [2]byte{'\r', '\n'} {
			return out, false, errRelayHTTP
		}
	}
}

func put(w *bufio.Writer, parts ...string) {
	for _, p := range parts {
		w.WriteString(p)
	}
}

func httpToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"(),/:;<=>?@[\]{}`, c) >= 0 {
			return false
		}
	}
	return true
}

func headerValue(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < ' ' && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

func noNewline(r rune) rune {
	if r == '\r' || r == '\n' {
		return ' '
	}
	return r
}

func bodyAllowed(status int) bool {
	return status >= 200 && status != 204 && status != 304
}

func statusText(code int) string {
	switch code {
	case 200:
		return "OK"
	case 201:
		return "Created"
	case 202:
		return "Accepted"
	case 204:
		return "No Content"
	case 400:
		return "Bad Request"
	case 401:
		return "Unauthorized"
	case 403:
		return "Forbidden"
	case 404:
		return "Not Found"
	case 405:
		return "Method Not Allowed"
	case 406:
		return "Not Acceptable"
	case 413:
		return "Request Entity Too Large"
	case 415:
		return "Unsupported Media Type"
	case 429:
		return "Too Many Requests"
	case 500:
		return "Internal Server Error"
	case 502:
		return "Bad Gateway"
	case 503:
		return "Service Unavailable"
	case 504:
		return "Gateway Timeout"
	}
	return "status code " + strconv.Itoa(code)
}
