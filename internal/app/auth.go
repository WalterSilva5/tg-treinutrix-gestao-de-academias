package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

const TokenTTL = 12 * time.Hour

// Formato compatível com o Node: scrypt$<salt hex>$<hash hex>.
// O Node passa a STRING hex do salt (não os bytes decodificados) ao
// crypto.scryptSync, com N=16384, r=8, p=1, keylen=64. É preciso usar a
// mesma string como salt no Go para os hashes serem interoperáveis.
func hashPassword(senha string) string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	salt := hex.EncodeToString(raw)
	hash, err := scrypt.Key([]byte(senha), []byte(salt), 16384, 8, 1, 64)
	if err != nil {
		return ""
	}
	return "scrypt$" + salt + "$" + hex.EncodeToString(hash)
}

var (
	saltRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hashRE = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

func verifyPassword(senha, stored string) bool {
	if !strings.HasPrefix(stored, "scrypt$") {
		return false
	}
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || !saltRE.MatchString(parts[1]) || !hashRE.MatchString(parts[2]) {
		return false
	}
	calc, err := scrypt.Key([]byte(senha), []byte(parts[1]), 16384, 8, 1, 64)
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(calc, want) == 1
}

func loadOrCreateSecret(file string) string {
	if b, err := os.ReadFile(file); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 32 {
			return s
		}
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	novo := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err == nil {
		_ = os.WriteFile(file, []byte(novo), 0o600)
	}
	return novo
}

type TokenPayload struct {
	Sub    string `json:"sub"`
	Perfil string `json:"perfil"`
	Nome   string `json:"nome"`
	Ver    int    `json:"ver"`
	Epoch  int    `json:"epoch"`
	Exp    int64  `json:"exp"`
}

func issueToken(secret string, p TokenPayload, ttl time.Duration) string {
	p.Exp = time.Now().Add(ttl).UnixMilli()
	raw, _ := json.Marshal(p)
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig
}

func verifyToken(secret, token string) *TokenPayload {
	if token == "" || !strings.Contains(token, ".") {
		return nil
	}
	parts := strings.SplitN(token, ".", 2)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	expect := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if len(parts[1]) != len(expect) || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expect)) != 1 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil
	}
	var p TokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil
	}
	if p.Exp < time.Now().UnixMilli() {
		return nil
	}
	return &p
}

// authenticate procura primeiro em operadores (login) e depois em pessoas
// (matrícula ou id, senha inicial = matrícula).
func (a *App) authenticate(login, senha string) *TokenPayload {
	l := strings.TrimSpace(login)
	for _, u := range a.st.Users {
		if u.Login == l && verifyPassword(senha, u.SenhaHash) {
			return &TokenPayload{Sub: u.ID, Perfil: u.Perfil, Nome: u.Nome, Ver: u.TokenVersion}
		}
	}
	for _, p := range a.st.Persons {
		if (p.Matricula == l || p.ID == l) && verifyPassword(senha, p.SenhaHash) {
			return &TokenPayload{Sub: p.ID, Perfil: "aluno", Nome: p.Nome, Ver: p.TokenVersion}
		}
	}
	return nil
}

func (a *App) entryOf(sub, perfil string) any {
	if perfil == "aluno" {
		if p := a.personByID(sub); p != nil {
			return p
		}
		return nil
	}
	if u := a.userByID(sub); u != nil {
		return u
	}
	return nil
}

func fmtAuditID() string { return fmt.Sprintf("aud_%d", time.Now().UnixMilli()) }
