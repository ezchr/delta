package bridge

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// Connections that load the same pack get one copy, which is freed once the last of them closed.
func TestSharedPacks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pack.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("manifest.json")
	w.Write([]byte(`{"format_version":2,"header":{"name":"shared","uuid":"5b0f3c0e-8d5a-4d0a-9d52-0a3f0c6a1b11","version":[1,0,0]},"modules":[{"type":"resources","uuid":"5b0f3c0e-8d5a-4d0a-9d52-0a3f0c6a1b12","version":[1,0,0]}]}`))
	zw.Close()
	f.Close()
	made, err := resource.ReadPath(path)
	if err != nil {
		t.Fatal(err)
	}
	key := packKey(made)
	c := sharedCache{minecraft.DirResourcePackCache{Dir: t.TempDir()}}
	first, firstDone := context.WithCancel(context.Background())
	second, secondDone := context.WithCancel(context.Background())
	if err := c.Store(first, key, made); err != nil {
		t.Fatal(err)
	}
	a, err := c.Load(first, key)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Load(second, key)
	if err != nil {
		t.Fatal(err)
	}
	if a != made || b != made || packShare.shared(made.WithContentKey("k")) != made {
		t.Fatal("not one copy")
	}
	made, a, b = nil, nil, nil
	firstDone()
	runtime.GC()
	if packShare.get(key) == nil {
		t.Fatal("freed while a connection holds it")
	}
	secondDone()
	for end := time.Now().Add(5 * time.Second); packShare.get(key) != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("kept after the last connection closed")
		}
		runtime.GC()
	}
	// Read from the folder again.
	third, thirdDone := context.WithCancel(context.Background())
	defer thirdDone()
	if pk, err := c.Load(third, key); err != nil || pk == nil {
		t.Fatal("not on disk", err)
	}
}
