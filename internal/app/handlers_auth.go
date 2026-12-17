package app

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var loginRE = regexp.MustCompile(`^[A-Za-z0-9._@-]{3,40}$`)

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) error {
	ip := clientIP(r)
	if a.loginBlocked(ip) {
		return errf(429, "muitas tentativas — aguarde alguns minutos")
	}
	b, err := a.readObj(r)
	if err != nil {
		return err
	}
	who := a.authenticate(sget(b, "login"), anyToString(b["senha"]))
	if who == nil {
		a.loginFailed(ip)
		return errf(401, "credenciais inválidas")
	}
	delete(a.loginAttempts, ip)
	must := false
	if who.Perfil == "aluno" {
		if p := a.personByID(who.Sub); p != nil {
			who.Ver = p.TokenVersion
			must = p.MustChangePassword
		}
	} else if u := a.userByID(who.Sub); u != nil {
		who.Ver = u.TokenVersion
		must = u.MustChangePassword
	}
	who.Epoch = a.st.Meta.SessionEpoch
	token := issueToken(a.cfg.AuthSecret, *who, TokenTTL)
	a.setSessionCookie(w, token)
	a.send(w, 200, Obj{
		"sub": who.Sub, "perfil": who.Perfil, "nome": who.Nome,
		"token": token, "mustChangePassword": must,
	})
	return nil
}

func (a *App) handleRecoverAdmin(w http.ResponseWriter, r *http.Request) error {
	if !ehLoopback(r) {
		return errf(403, "somente na máquina local")
	}
	b, err := a.readObj(r)
	if err != nil {
		return err
	}
	login := strings.TrimSpace(sget(b, "login"))
	if login == "" {
		login = a.cfg.SeedAdminLogin
		if login == "" {
			login = "admin"
		}
	}
	if len([]rune(login)) > 60 {
		login = string([]rune(login)[:60])
	}
	senha := anyToString(b["senha"])
	if senha == "" {
		senha = a.cfg.SeedAdminPassword
		if senha == "" {
			senha = "admin123"
		}
	}
	if len(senha) < 4 {
		return errf(400, "senha curta (mín. 4)")
	}
	var admin *User
	for _, u := range a.st.Users {
		if u.Login == login {
			admin = u
			break
		}
	}
	if admin == nil {
		admin = a.userByID("usr_admin")
	}
	if admin == nil {
		for _, u := range a.st.Users {
			if u.Perfil == "gerencia" {
				admin = u
				break
			}
		}
	}
	if admin == nil {
		admin = &User{ID: "usr_admin", Nome: "Administrador", Login: login}
		a.st.Users = append(a.st.Users, admin)
	}
	admin.Login = login
	if admin.Nome == "" {
		admin.Nome = "Administrador"
	}
	admin.Perfil = "gerencia"
	admin.SenhaHash = hashPassword(senha)
	admin.TokenVersion++
	admin.MustChangePassword = false
	a.loginAttempts = map[string]*rateEntry{}
	_ = a.saveState()
	return a.sendJSON(w, 200, Obj{"ok": true, "login": login})
}

// sendJSON apenas delega para a.send e retorna nil (auxiliar de leitura).
func (a *App) sendJSON(w http.ResponseWriter, status int, v any) error {
	a.send(w, status, v)
	return nil
}

func (a *App) handleAuthRoutes(w http.ResponseWriter, r *http.Request, method, path string, user *userCtx) (bool, error) {
	if method == "POST" && path == "/api/auth/logout" {
		if ent := a.entryOf(user.Sub, user.Perfil); ent != nil {
			switch e := ent.(type) {
			case *Person:
				e.TokenVersion++
			case *User:
				e.TokenVersion++
			}
		}
		a.clearSessionCookie(w)
		a.auditar(user, "LOGOUT", "", clientIP(r))
		_ = a.sendJSON(w, 200, Obj{"ok": true})
		return true, nil
	}

	if method == "POST" && path == "/api/auth/change-password" {
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		nova := anyToString(b["nova"])
		if nova == "" || len(nova) < 4 {
			return true, errf(400, "nova senha curta (mín. 4)")
		}
		ent := a.entryOf(user.Sub, user.Perfil)
		var hash *string
		switch e := ent.(type) {
		case *Person:
			hash = &e.SenhaHash
		case *User:
			hash = &e.SenhaHash
		}
		if ent == nil || !verifyPassword(anyToString(b["atual"]), *hash) {
			return true, errf(401, "senha atual incorreta")
		}
		*hash = hashPassword(nova)
		var ver int
		switch e := ent.(type) {
		case *Person:
			e.MustChangePassword = false
			e.TokenVersion++
			ver = e.TokenVersion
		case *User:
			e.MustChangePassword = false
			e.TokenVersion++
			ver = e.TokenVersion
		}
		payload := TokenPayload{Sub: user.Sub, Perfil: user.Perfil, Nome: user.Nome, Ver: ver, Epoch: a.st.Meta.SessionEpoch}
		token := issueToken(a.cfg.AuthSecret, payload, TokenTTL)
		a.setSessionCookie(w, token)
		a.auditar(user, "SENHA_ALTERADA", "", clientIP(r))
		a.send(w, 200, Obj{
			"ok": true, "token": token, "sub": user.Sub, "perfil": user.Perfil,
			"nome": user.Nome, "mustChangePassword": false,
		})
		return true, nil
	}

	if path == "/api/users" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		if method == "GET" {
			out := make([]Obj, 0, len(a.st.Users))
			for _, u := range a.st.Users {
				out = append(out, userToMap(u, false))
			}
			a.send(w, 200, out)
			return true, nil
		}
		if method == "POST" {
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			login := anyToString(b["login"])
			senha := anyToString(b["senha"])
			if login == "" || senha == "" || len(senha) < 4 {
				return true, errf(400, "login e senha (mín. 4) obrigatórios")
			}
			if !loginRE.MatchString(login) {
				return true, errf(400, "login inválido (3-40, letras/números/._@-)")
			}
			perfil := sget(b, "perfil")
			if perfil != "recepcao" && perfil != "gerencia" {
				return true, errf(400, "perfil deve ser recepcao|gerencia")
			}
			if a.userByLogin(login) != nil {
				return true, errf(409, "login já existe")
			}
			nome := cleanText(b["nome"], 120)
			if nome == "" {
				nome = login
			}
			u := &User{ID: a.nextID("usr"), Nome: nome, Login: login, SenhaHash: hashPassword(senha), Perfil: perfil}
			a.st.Users = append(a.st.Users, u)
			a.send(w, 201, userToMap(u, false))
			return true, nil
		}
	}
	return false, nil
}

var _ = fmt.Sprintf
