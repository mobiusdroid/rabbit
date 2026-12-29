package internal

import (
	"mime"
	"net"
	"net/http"
	"strings"
)

// Inline scripts and styles stay blocked, so text that slipped past the template's
// escaping still could not run. The data: images are icons in Pico's stylesheet.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// addResponseHeaders wraps next with the browser security and connection settings.
func addResponseHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Chrome can replay a POST on a reused connection if it receives no
		// response headers. Any request could supply that connection, even a GET.
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// allowLocalhostOnly returns a handler that passes requests addressed to localhost or
// 127.0.0.1, on any port, to next and answers all others with status 403.
func allowLocalhostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}

		// A website can point its own domain at 127.0.0.1 (DNS rebinding), and browsers
		// would then let it read this app's pages. The Host header still names that domain.
		switch strings.ToLower(host) {
		case "localhost", "127.0.0.1":
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "Forbidden: invalid host", http.StatusForbidden)
		}
	})
}

// refuseUploads returns a handler that passes requests with no body, or with a plain
// form as the body, to next and answers all others with status 415.
func refuseUploads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reading a form value would otherwise save uploaded files to disk, even though
		// no page asks for any. An unparsable type is left empty, so it is refused too.
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.ContentLength != 0 && mediaType != "application/x-www-form-urlencoded" {
			http.Error(w, "File uploads are not accepted", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}
