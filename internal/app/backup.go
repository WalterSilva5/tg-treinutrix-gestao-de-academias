package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var backupFileRE = regexp.MustCompile(`^painel_[\w\-:.]+\.json$`)

func backupStamp(t time.Time) string {
	s := t.UTC().Format("2006-01-02T15:04:05.000Z")
	s = strings.ReplaceAll(s, ":", "-")
	s = strings.ReplaceAll(s, ".", "-")
	return s
}

func copyDir(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// doBackup gera snapshot JSON + pasta de fotos + cópia do banco SQLite.
func (a *App) doBackup(now time.Time) (Obj, error) {
	if err := os.MkdirAll(a.cfg.BackupDir, 0o755); err != nil {
		return nil, err
	}
	stamp := backupStamp(now)
	file := "painel_" + stamp + ".json"
	cp := *a.st
	cp.V = StateVersion
	cp.At = now.UTC().Format("2006-01-02T15:04:05.000Z")
	cp.Events = a.events
	raw, err := json.Marshal(&cp)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(a.cfg.BackupDir, file), raw, 0o644); err != nil {
		return nil, err
	}
	a.st.Meta.LastBackupAt = strPtr(cp.At)
	photoDest := filepath.Join(a.cfg.BackupDir, "photos-"+stamp)
	hasPhotos := false
	if _, err := os.Stat(a.cfg.PhotoDir); err == nil {
		if err := copyDir(a.cfg.PhotoDir, photoDest); err == nil {
			hasPhotos = true
		}
	}
	// Cópia do banco (WAL consolidado).
	a.checkpointDB()
	if _, err := os.Stat(a.cfg.DBFile); err == nil {
		_ = copyFile(a.cfg.DBFile, filepath.Join(a.cfg.BackupDir, "painel_"+stamp+".db"))
	}
	// Retenção: mantém os N mais recentes (JSON + banco + fotos).
	all := a.listBackups()
	names := make([]string, 0, len(all))
	for _, b := range all {
		names = append(names, sget(b, "file"))
	}
	sort.Strings(names)
	if len(names) > a.cfg.BackupKeep {
		for _, old := range names[:len(names)-a.cfg.BackupKeep] {
			_ = os.Remove(filepath.Join(a.cfg.BackupDir, old))
			oldStamp := strings.TrimSuffix(strings.TrimPrefix(old, "painel_"), ".json")
			_ = os.RemoveAll(filepath.Join(a.cfg.BackupDir, "photos-"+oldStamp))
			_ = os.Remove(filepath.Join(a.cfg.BackupDir, "painel_"+oldStamp+".db"))
		}
	}
	return Obj{"file": file, "at": cp.At, "photos": hasPhotos}, nil
}

func (a *App) listBackups() []Obj {
	_ = os.MkdirAll(a.cfg.BackupDir, 0o755)
	entries, err := os.ReadDir(a.cfg.BackupDir)
	if err != nil {
		return []Obj{}
	}
	out := []Obj{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "painel_") || !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Obj{"file": name, "size": info.Size()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return sget(out[i], "file") > sget(out[j], "file")
	})
	return out
}

// doRestore valida o arquivo, substitui o estado/eventos e devolve as fotos.
func (a *App) doRestore(file string) (Obj, error) {
	if !backupFileRE.MatchString(file) {
		return nil, errors.New("arquivo inválido")
	}
	full := filepath.Join(a.cfg.BackupDir, filepath.Base(file))
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	st, err := hydrate(raw)
	if err != nil {
		return nil, err
	}
	events := st.Events
	if events == nil {
		events = []Obj{}
	}
	st.Events = nil
	a.st = st
	a.events = events
	a.replaceEventsDB()
	// Devolve as fotos do snapshot, quando existirem.
	stamp := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "painel_"), ".json")
	photoSrc := filepath.Join(a.cfg.BackupDir, "photos-"+stamp)
	if _, err := os.Stat(photoSrc); err == nil {
		_ = copyDir(photoSrc, a.cfg.PhotoDir)
	}
	return Obj{"file": file, "at": st.At}, nil
}

func fmtStampNow() string { return backupStamp(time.Now()) }

var _ = fmt.Sprintf
