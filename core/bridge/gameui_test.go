package bridge

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The UI files are taken out of a big zip with range requests; nothing is left when it fails.
func TestFetchGameUI(t *testing.T) {
	big := make([]byte, 6<<20)
	rand.Read(big)
	make1 := func(files map[string][]byte) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for _, n := range []string{"r/resource_pack/textures/blocks/big.png", "r/resource_pack/ui/server_form.json", "r/resource_pack/textures/ui/a.png",
			"r/behavior_pack/ui/no.json", "r/resource_pack/texts/en_US.lang", "r/resource_pack/ui/../../../out.json"} {
			if data, ok := files[n]; ok {
				f, _ := w.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
				f.Write(data)
			}
		}
		w.Close()
		return b.Bytes()
	}
	var body []byte
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &countWriter{ResponseWriter: w, n: &sent}
		http.ServeContent(cw, r, "a.zip", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	files := map[string][]byte{"r/resource_pack/textures/blocks/big.png": big, "r/resource_pack/ui/server_form.json": []byte("{}"),
		"r/resource_pack/textures/ui/a.png": []byte("png"), "r/behavior_pack/ui/no.json": []byte("x"), "r/resource_pack/texts/en_US.lang": []byte("a=b")}
	body = make1(files)
	dir := filepath.Join(t.TempDir(), "game_ui")
	n, err := fetchGameUI(srv.URL, dir)
	if err != nil || n != 3 {
		t.Fatalf("%d files, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "textures", "ui", "a.png")); string(b) != "png" {
		t.Errorf("a.png: %q", b)
	}
	if sent > 3<<20 {
		t.Errorf("%d of %d bytes fetched", sent, len(body))
	}

	files["r/resource_pack/ui/../../../out.json"] = []byte("x")
	body = make1(files)
	bad := filepath.Join(t.TempDir(), "game_ui")
	if _, err := fetchGameUI(srv.URL, bad); err == nil {
		t.Error("a path out of the folder was taken")
	}
	for _, d := range []string{bad, bad + ".part"} {
		if _, err := os.Stat(d); err == nil {
			t.Errorf("%s left behind", d)
		}
	}
	// The real release: DELTA_GAMEUI_FETCH=1 only.
	if os.Getenv("DELTA_GAMEUI_FETCH") != "" {
		if n, err := fetchGameUI(gameUIURL, filepath.Join(t.TempDir(), "g")); err != nil || n < 1000 {
			t.Errorf("release: %d files, %v", n, err)
		}
	}
}

type countWriter struct {
	http.ResponseWriter
	n *int
}

func (c *countWriter) Write(b []byte) (int, error) { *c.n += len(b); return c.ResponseWriter.Write(b) }
