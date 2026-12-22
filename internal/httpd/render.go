package httpd

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
)

//go:embed views static
var files embed.FS

var views = template.Must(template.New("").Funcs(template.FuncMap{
	"asset": asset,
	"run":   func(where, line string) command { return command{Where: where, Line: line} },
	"big":   func(line string) command { return command{Line: line, Big: true} },
	"line":  func(line string) command { return command{Line: line} },
}).ParseFS(files, "views/*.html"))

// command is something to copy and run elsewhere.
type command struct {
	Where string // on which computer, or ""
	Line  string
	Big   bool
}

// assetVersion changes with the files in static, which browsers keep for good.
var assetVersion = func() string {
	sum := sha256.New()
	err := fs.WalkDir(files, "static", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := files.ReadFile(name)
		fmt.Fprintf(sum, "%s %d\n%s", name, len(content), content)
		return err
	})
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(sum.Sum(nil))[:12]
}()

// asset is the address of a file in static.
func asset(name string) string { return path.Join("/static", assetVersion, name) }

func static(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	content, err := files.ReadFile("static/" + name)
	if err != nil || r.PathValue("version") != assetVersion {
		http.Error(w, "没有这个文件", http.StatusNotFound)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	switch path.Ext(name) { // whatever the system thinks they are
	case ".woff2":
		contentType = "font/woff2"
	case ".txt":
		contentType = "text/plain; charset=utf-8"
	case ".js":
		contentType = "text/javascript; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
}

// frame is what is around the content of every page.
type frame struct {
	Title   string
	Address string         // what the browser should show; empty leaves it as it is
	Who     ops.WebSession // nobody on the login page
	Section string         // of the navigation: machines, people or log
	Refused string         // see refusal
	Tested  *tested        // the test message that has just been sent

	Alerts bool // on
	Bell   *bell
	Clock  string // when this was the case, such as 14:58
	Zone   string // the time zone of all times, such as UTC+8
	Offset int    // the same in minutes
	Body   template.HTML
}

// Viewer changes with who is looking and what they may do.
func (f frame) Viewer() string {
	if f.Who.Member {
		return f.Who.Person + " member"
	}
	return f.Who.Person + " admin"
}

// refusal marks a page that is there instead of what was asked for. An open page
// that asks again shows it, or goes back from it. What came of a form stays until
// somebody goes on: the page would answer something else when it is asked again.
func refusal(r *http.Request) string {
	if r.Method == http.MethodPost {
		return "sent"
	}
	return "asked"
}

// show renders the view with that name inside the frame.
func (s *site) show(w http.ResponseWriter, r *http.Request, code int, view string, f frame, data any) {
	now := time.Now().In(time.Local)
	if f.Who.Person != "" && !f.Who.Member {
		var err error
		if f.Alerts, f.Bell, err = s.bell(r.Context(), f.Who, f.Tested, now); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	f.Clock = now.Format("15:04")
	_, seconds := now.Zone()
	f.Offset, f.Zone = seconds/60, zoneName(seconds)
	var body, out bytes.Buffer
	err := views.ExecuteTemplate(&body, view, data)
	if err == nil {
		f.Body = template.HTML(body.String()) // comes out of a template, so it is escaped
		err = views.ExecuteTemplate(&out, "frame", f)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// An open page asks every few seconds. Mostly nothing has changed.
	if r.Header.Get(pollHeader) != "" && code == http.StatusOK {
		sum := sha256.Sum256(out.Bytes())
		tag := `"` + hex.EncodeToString(sum[:16]) + `"`
		w.Header().Set("ETag", tag)
		if strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == tag { // a proxy that compresses adds W/
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(out.Bytes())
}

// effects answers only with what a form would do, for the page to put in place.
func (s *site) effects(w http.ResponseWriter, r *http.Request, view string, data any) {
	var out bytes.Buffer
	if err := views.ExecuteTemplate(&out, view, data); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(out.Bytes())
}

func zoneName(seconds int) string {
	if seconds == 0 {
		return "UTC"
	}
	sign := "+"
	if seconds < 0 {
		sign, seconds = "-", -seconds
	}
	name := fmt.Sprintf("UTC%s%d", sign, seconds/3600)
	if minutes := seconds / 60 % 60; minutes != 0 {
		name += fmt.Sprintf(":%02d", minutes)
	}
	return name
}

// fail is for what should not happen. The cause is only for the log. It can happen
// that somebody stops being an administrator while hop is answering them.
func (s *site) fail(w http.ResponseWriter, r *http.Request, err error) {
	if who, ok := r.Context().Value(whoKey{}).(ops.WebSession); ok && errors.Is(err, ops.ErrNotAllowed) {
		s.forbidden(w, r, who)
		return
	}
	if r.Context().Err() == nil {
		slog.Error("cannot answer a web request", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	http.Error(w, "hop 内部出错了，原因记在服务器上 hop 的日志里。过一会儿刷新页面再看。", http.StatusInternalServerError)
}

func (s *site) notFound(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	s.show(w, r, http.StatusNotFound, "missing", frame{Title: "没有这个页面", Refused: refusal(r), Who: who}, missing{Name: "没有这个页面"})
}

// forbidden is for members who ask for what only administrators can do.
func (s *site) forbidden(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	who.Member = true // perhaps only since a moment ago
	title := "这个页面只有管理员能打开"
	if r.Method == http.MethodPost {
		title = "没有执行，这个操作只有管理员能用"
	}
	s.show(w, r, http.StatusForbidden, "forbidden", frame{Title: title, Refused: refusal(r), Who: who}, title)
}
