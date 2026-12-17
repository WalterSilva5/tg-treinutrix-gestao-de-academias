package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Servidor HTTP: mesmas rotas, status e JSON do api/src/server.js.

var staticTypes = map[string]string{
	"/":                     "text/html",
	"/index.html":           "text/html",
	"/manifest.webmanifest": "application/manifest+json",
	"/sw.js":                "application/javascript",
	"/icon.svg":             "image/svg+xml",
	"/qr.js":                "application/javascript",
	"/evento.html":          "text/html",
	"/sorteio.html":         "text/html",
}

const cspHeader = "default-src 'self'; base-uri 'self'; frame-ancestors 'none'; object-src 'none'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; script-src 'self' 'unsafe-inline'; connect-src 'self'; font-src 'self' https://fonts.gstatic.com data:"

const cookieName = "painel_token"

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func errf(status int, msg string) error { return &apiError{Status: status, Msg: msg} }

type userCtx struct {
	*TokenPayload
	MustChange bool
}

type trackedWriter struct {
	http.ResponseWriter
	written bool
}

func (t *trackedWriter) WriteHeader(code int) {
	t.written = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackedWriter) Write(b []byte) (int, error) {
	t.written = true
	return t.ResponseWriter.Write(b)
}

func (a *App) Handler(assets fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.serveHTTP(&trackedWriter{ResponseWriter: w}, r, assets)
	})
}

func (a *App) serveHTTP(tw *trackedWriter, r *http.Request, assets fs.FS) {
	h := tw.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
	h.Set("Content-Security-Policy", cspHeader)
	if a.cfg.CORSOrigin != "" {
		h.Set("Access-Control-Allow-Origin", a.cfg.CORSOrigin)
		h.Set("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		if a.cfg.CORSOrigin != "" {
			h.Set("Access-Control-Allow-Methods", "GET,POST,PATCH,PUT,DELETE,OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		}
		tw.WriteHeader(http.StatusNoContent)
		return
	}

	// Serializa o acesso ao estado (o Node é single-thread; aqui um mutex).
	a.mu.Lock()
	defer func() {
		if rec := recover(); rec != nil {
			if !tw.written {
				a.send(tw, 500, Obj{"error": "erro interno"})
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodOptions {
			_ = a.saveState()
		}
		a.mu.Unlock()
	}()

	a.route(tw, r, assets)
}

func (a *App) send(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		raw = []byte(`{"error":"erro interno"}`)
		status = 500
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (a *App) sendErr(w http.ResponseWriter, status int, msg string) {
	a.send(w, status, Obj{"error": msg})
}

func (a *App) fail(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		if ae.Status >= 500 {
			a.sendErr(w, ae.Status, "erro interno")
			return
		}
		a.sendErr(w, ae.Status, ae.Msg)
		return
	}
	a.sendErr(w, 500, "erro interno")
}

// readObj lê o corpo JSON como Obj (vazio vira {}).
func (a *App) readObj(r *http.Request) (Obj, error) {
	if r.Body == nil {
		return Obj{}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, a.cfg.MaxBody+1))
	if err != nil {
		return nil, errf(400, "JSON inválido")
	}
	if int64(len(raw)) > a.cfg.MaxBody {
		return nil, errf(413, fmt.Sprintf("corpo maior que %d KB", a.cfg.MaxBody/1024))
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return Obj{}, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, errf(400, "JSON inválido")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return Obj{}, nil
	}
	return Obj(obj), nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func ehLoopback(r *http.Request) bool {
	ip := clientIP(r)
	return ip == "127.0.0.1" || ip == "::1"
}

var bearerRE = regexp.MustCompile(`^Bearer (.+)$`)

func (a *App) getUser(r *http.Request, u *url.URL) *userCtx {
	var payload *TokenPayload
	if h := r.Header.Get("Authorization"); h != "" {
		if m := bearerRE.FindStringSubmatch(h); m != nil {
			payload = verifyToken(a.cfg.AuthSecret, m[1])
		}
	}
	if payload == nil {
		if c, err := r.Cookie(cookieName); err == nil {
			val, _ := url.QueryUnescape(c.Value)
			payload = verifyToken(a.cfg.AuthSecret, val)
		}
	}
	// <img> não envia cabeçalho: aceita token na query somente na rota de foto.
	if payload == nil && strings.HasSuffix(u.Path, "/photo") {
		if t := u.Query().Get("t"); t != "" {
			payload = verifyToken(a.cfg.AuthSecret, t)
		}
	}
	if payload == nil {
		return nil
	}
	if payload.Epoch != a.st.Meta.SessionEpoch {
		return nil
	}
	var mustChange bool
	if payload.Perfil == "aluno" {
		p := a.personByID(payload.Sub)
		if p == nil || payload.Ver != p.TokenVersion {
			return nil
		}
		mustChange = p.MustChangePassword
	} else {
		usr := a.userByID(payload.Sub)
		if usr == nil || payload.Ver != usr.TokenVersion {
			return nil
		}
		mustChange = usr.MustChangePassword
	}
	return &userCtx{TokenPayload: payload, MustChange: mustChange}
}

func (a *App) setSessionCookie(w http.ResponseWriter, token string) {
	c := &http.Cookie{
		Name: cookieName, Value: url.QueryEscape(token), Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(TokenTTL / time.Second),
		Secure: a.cfg.CookieSecure,
	}
	http.SetCookie(w, c)
}

func (a *App) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// ---- limites simples (login e exportações) ----

func (a *App) hitLimit(m map[string]*rateEntry, key string, max int, window time.Duration) bool {
	now := time.Now()
	e := m[key]
	if e == nil || now.After(e.Until) {
		m[key] = &rateEntry{Count: 1, Until: now.Add(window)}
		return true
	}
	if e.Count >= max {
		return false
	}
	e.Count++
	return true
}

func (a *App) loginBlocked(ip string) bool {
	e := a.loginAttempts[ip]
	if e == nil {
		return false
	}
	if time.Now().After(e.Until) {
		delete(a.loginAttempts, ip)
		return false
	}
	return e.Count >= a.cfg.LoginMaxFails
}

func (a *App) loginFailed(ip string) {
	e := a.loginAttempts[ip]
	if e == nil {
		e = &rateEntry{}
		a.loginAttempts[ip] = e
	}
	e.Count++
	e.Until = time.Now().Add(a.cfg.LoginWindow)
	if len(a.loginAttempts) > 2000 {
		a.loginAttempts = map[string]*rateEntry{}
	}
}

func (a *App) auditar(u *userCtx, acao, detalhe, ip string) {
	por := "sistema"
	perfil := ""
	if u != nil {
		if u.Nome != "" {
			por = u.Nome
		} else {
			por = u.Sub
		}
		perfil = u.Perfil
	}
	if len([]rune(detalhe)) > 300 {
		detalhe = string([]rune(detalhe)[:300])
	}
	a.st.Audit = append([]Obj{{
		"id": a.nextID("aud"), "em": nowISO(), "por": por, "perfil": perfil,
		"ip": ip, "acao": acao, "detalhe": detalhe,
	}}, a.st.Audit...)
	if len(a.st.Audit) > 2000 {
		a.st.Audit = a.st.Audit[:2000]
	}
}

func (a *App) serveStatic(w http.ResponseWriter, assets fs.FS, path string) bool {
	ct, ok := staticTypes[path]
	if !ok || assets == nil {
		return false
	}
	name := strings.TrimPrefix(path, "/")
	if path == "/" {
		name = "index.html"
	}
	data, err := fs.ReadFile(assets, name)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", ct+"; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(200)
	_, _ = w.Write(data)
	return true
}

var (
	rePaginaEvento  = regexp.MustCompile(`^/e/[A-Za-z0-9]{6,64}/?$`)
	rePaginaSorteio = regexp.MustCompile(`^/s/[A-Za-z0-9]{6,64}/?$`)
)

// route despacha as rotas. Deve ser chamado com a.mu adquirido.
func (a *App) route(w http.ResponseWriter, r *http.Request, assets fs.FS) {
	u, err := url.Parse(r.URL.RequestURI())
	if err != nil {
		a.sendErr(w, 400, "URL inválida")
		return
	}
	if u.Path == "" {
		u.Path = "/"
	}
	method := r.Method
	path := u.Path

	// ---- públicas ----
	if method == "GET" && path == "/health" {
		a.send(w, 200, Obj{"ok": true, "storage": "sqlite", "version": a.cfg.Version, "commit": a.cfg.Commit})
		return
	}
	if method == "POST" && path == "/api/auth/login" {
		if err := a.handleLogin(w, r); err != nil {
			a.fail(w, err)
		}
		return
	}
	if method == "POST" && path == "/api/auth/recover-admin" {
		if err := a.handleRecoverAdmin(w, r); err != nil {
			a.fail(w, err)
		}
		return
	}
	// Inscrição pública por link/QR e tela pública do sorteio (sem login).
	if handled, perr := a.handlePublicRoutes(w, r, method, path); handled || perr != nil {
		if perr != nil {
			a.fail(w, perr)
		}
		return
	}

	// ---- autenticação ----
	var user *userCtx
	if strings.HasPrefix(path, "/api/") {
		user = a.getUser(r, u)
		if user == nil {
			a.sendErr(w, 401, "não autenticado")
			return
		}
		trocaObrigatoria := path == "/api/auth/change-password" || path == "/api/auth/logout"
		if user.MustChange && method != "GET" && !trocaObrigatoria {
			a.sendErr(w, 403, "troque a senha inicial antes de continuar")
			return
		}
	}

	handled, derr := a.dispatch(w, r, u, user)
	if derr != nil {
		a.fail(w, derr)
		return
	}
	if handled {
		return
	}

	// Páginas públicas de evento/sorteio e arquivos estáticos.
	if method == "GET" && assets != nil {
		if rePaginaEvento.MatchString(path) {
			if data, err := fs.ReadFile(assets, "evento.html"); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(200)
				_, _ = w.Write(data)
				return
			}
		}
		if rePaginaSorteio.MatchString(path) {
			if data, err := fs.ReadFile(assets, "sorteio.html"); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(200)
				_, _ = w.Write(data)
				return
			}
		}
		if a.serveStatic(w, assets, path) {
			return
		}
	}
	a.sendErr(w, 404, "not_found")
}
