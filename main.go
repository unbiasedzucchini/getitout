package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed index.html
var indexHTML []byte

var db *sql.DB

func main() {
	dbPath := "getitout.db"
	if v := os.Getenv("DB_PATH"); v != "" {
		dbPath = v
	}
	var err error
	db, err = sql.Open("sqlite", dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Create table
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS entries (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type TEXT NOT NULL,
		content BLOB,
		filename TEXT,
		mime_type TEXT,
		preview TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/api/entries", handleEntries)
	http.HandleFunc("/api/capture", handleCapture)
	http.HandleFunc("/api/upload", handleUpload)
	http.HandleFunc("/api/entry/", handleEntry)

	log.Println("Listening on :8000")
	log.Fatal(http.ListenAndServe(":8000", nil))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(indexHTML)
}

type Entry struct {
	ID        int    `json:"id"`
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	Filename  string `json:"filename,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	Preview   string `json:"preview"`
	CreatedAt string `json:"created_at"`
}

func handleEntries(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`SELECT id, type, COALESCE(filename,''), COALESCE(preview,''), created_at FROM entries ORDER BY id DESC LIMIT 50`)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var e Entry
		rows.Scan(&e.ID, &e.Type, &e.Filename, &e.Preview, &e.CreatedAt)
		entries = append(entries, e)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(entries)
}

func handleCapture(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", 405)
		return
	}
	var req struct {
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	preview := req.Content
	if len(preview) > 100 {
		preview = preview[:100]
	}
	res, err := db.Exec(`INSERT INTO entries (type, content, preview) VALUES (?, ?, ?)`,
		req.Type, []byte(req.Content), preview)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	id, _ := res.LastInsertId()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int64{"id": id})
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", 405)
		return
	}
	r.ParseMultipartForm(100 << 20) // 100MB max
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	mime := header.Header.Get("Content-Type")
	name := header.Filename
	ext := filepath.Ext(name)
	preview := fmt.Sprintf("%s (%s, %s)", name, mime, humanSize(len(data)))

	res, err := db.Exec(`INSERT INTO entries (type, content, filename, mime_type, preview) VALUES (?, ?, ?, ?, ?)`,
		"file", data, name, mime, preview)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	_ = ext
	id, _ := res.LastInsertId()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int64{"id": id})
}

func handleEntry(w http.ResponseWriter, r *http.Request) {
	// Routes: /api/entry/{id} and /api/entry/{id}/download
	path := r.URL.Path[len("/api/entry/"):]
	var idStr string
	download := false
	if i := len(path) - len("/download"); i > 0 && path[i:] == "/download" {
		idStr = path[:i]
		download = true
	} else {
		idStr = path
	}

	var e Entry
	var content []byte
	err := db.QueryRow(`SELECT id, type, content, COALESCE(filename,''), COALESCE(mime_type,''), preview, created_at FROM entries WHERE id=?`, idStr).Scan(
		&e.ID, &e.Type, &content, &e.Filename, &e.MimeType, &e.Preview, &e.CreatedAt)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}

	if download {
		name := e.Filename
		if name == "" {
			name = "entry.txt"
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
		if e.MimeType != "" {
			w.Header().Set("Content-Type", e.MimeType)
		}
		w.Write(content)
		return
	}

	// JSON response
	if e.Type == "file" {
		// Don't send blob in JSON, just metadata
		e.Content = fmt.Sprintf("/api/entry/%d/download", e.ID)
	} else {
		e.Content = string(content)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(e)
}

func humanSize(b int) string {
	switch {
	case b < 1024:
		return fmt.Sprintf("%d B", b)
	case b < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	}
}

func init() {
	_ = time.Now // ensure import
	_ = embed.FS{} // ensure import
}
