package web

import (
	"math"
	"net/http"
	"strings"
	"time"
)

// NewCookie is a cookie for the server only, for example for a session. With a lifetime below zero, the browser removes the
// cookie. A cookie in a Response is also Secure if the client uses HTTPS.
func NewCookie(name, value string, lifetime time.Duration) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(math.Floor(lifetime.Seconds())), HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// Token is the text after "Authorization: Bearer". Without it, it is the value of the cookie, or empty.
func Token(r *http.Request, cookie string) string {
	if scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " "); strings.EqualFold(scheme, "Bearer") {
		return token
	}
	if c, err := r.Cookie(cookie); err == nil {
		return c.Value
	}
	return ""
}

// setCookie adds Secure for a client that uses HTTPS. A browser then never sends the cookie without it.
func setCookie(w http.ResponseWriter, r *http.Request, c *http.Cookie) {
	own := *c
	own.Secure = own.Secure || r.URL.Scheme == schemeHTTPS
	http.SetCookie(w, &own)
}
