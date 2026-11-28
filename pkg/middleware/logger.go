package middleware

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ncarlier/webhookd/pkg/logger"
)

type key int

const (
	requestIDKey key = 0
)

// Logger is a middleware to log HTTP request
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := &responseObserver{ResponseWriter: w}
		start := time.Now()
		defer func() {
			requestID, ok := r.Context().Value(requestIDKey).(string)
			if !ok {
				requestID = "0"
			}
			logger.LogIf(
				logger.RequestOutputEnabled,
				slog.LevelInfo+1,
				// The path with secrets redacted (a status code or token in the query must never reach the log)
				fmt.Sprintf("%s %s %s", r.Method, redactedURL(r), r.Proto),
				"ip", getRequestIP(r),
				"time", start.Format("02/Jan/2006:15:04:05 -0700"),
				"duration", time.Since(start).Milliseconds(),
				"status", o.status,
				"bytes", o.written,
				"referer", r.Referer(),
				"ua", r.UserAgent(),
				"reqid", requestID,
			)
		}()
		next.ServeHTTP(o, r)
	})
}

// Query parameters whose values are secrets. Their value is logged only as "ok" (equal to the expected value from
// the environment), "wrong" or "set" (no expected value known), so attempts to guess them still show in the log.
var secretParams = map[string]string{"code": "STATUS_CODE", "token": "WEBHOOK_TOKEN", "password": "SERVICE_PASSWORD"}

func redactedURL(r *http.Request) string {
	q := r.URL.Query()
	if len(q) == 0 {
		return r.URL.Path
	}
	parts := make([]string, 0, len(q))
	for k, vs := range q {
		v := strings.Join(vs, ",")
		if envName, secret := secretParams[strings.ToLower(k)]; secret {
			want := os.Getenv(envName)
			switch {
			case want == "":
				v = "set"
			case subtle.ConstantTimeCompare([]byte(v), []byte(want)) == 1:
				v = "ok"
			default:
				v = "wrong"
			}
		} else if len(v) > 64 {
			v = v[:64] + "…"
		}
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(v))
	}
	sort.Strings(parts)
	return r.URL.Path + "?" + strings.Join(parts, "&")
}

// The visitor's address. Behind Cloudflare, CF-Connecting-IP is set by Cloudflare and can't be forged by the client
// (the left-most X-Forwarded-For entry can). Falls back to X-Forwarded-For, then the socket address.
func getRequestIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	ip := r.Header.Get("X-Forwarded-For")
	if ip == "" {
		ip = r.RemoteAddr
	}
	if comma := strings.Index(ip, ","); comma != -1 {
		ip = ip[0:comma]
	}
	if colon := strings.LastIndex(ip, ":"); colon != -1 {
		ip = ip[:colon]
	}

	return ip
}

type responseObserver struct {
	http.ResponseWriter
	status      int
	written     int64
	wroteHeader bool
}

func (o *responseObserver) Write(p []byte) (n int, err error) {
	if !o.wroteHeader {
		o.WriteHeader(http.StatusOK)
	}
	n, err = o.ResponseWriter.Write(p)
	o.written += int64(n)
	return
}

func (o *responseObserver) WriteHeader(code int) {
	o.ResponseWriter.WriteHeader(code)
	if o.wroteHeader {
		return
	}
	o.wroteHeader = true
	o.status = code
}

func (o *responseObserver) Flush() {
	flusher, ok := o.ResponseWriter.(http.Flusher)
	if ok {
		flusher.Flush()
	}
}
