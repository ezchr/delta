package bridge

import (
	"context"
	"runtime"
	"sync"
	"weak"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// A server's pack is one copy in memory however many connections use it: a resource.Pack is read
// only after it is made (its bytes through ReadAt), and a connection takes a shallow copy of it
// with its own content key. The copy shared here is held by every connection that was given it
// (until the connection closes) and by every conversion that reads it, and is freed when the last
// of them is gone.

type packShares struct {
	mu    sync.Mutex
	packs map[minecraft.ResourcePackCacheKey]weak.Pointer[resource.Pack]
}

var packShare = &packShares{packs: map[minecraft.ResourcePackCacheKey]weak.Pointer[resource.Pack]{}}

func packKey(pk *resource.Pack) minecraft.ResourcePackCacheKey {
	return minecraft.ResourcePackCacheKey{UUID: pk.UUID(), Version: pk.Version(), Size: uint64(pk.Len())}
}

// get is the shared pack of key, nil when nothing holds one.
func (s *packShares) get(key minecraft.ResourcePackCacheKey) *resource.Pack {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.packs[key].Value()
}

// add makes pk the shared copy of its pack, unless there is one already, and returns that.
func (s *packShares) add(pk *resource.Pack) *resource.Pack {
	key := packKey(pk)
	s.mu.Lock()
	defer s.mu.Unlock()
	if had := s.packs[key].Value(); had != nil && had.Checksum() == pk.Checksum() {
		return had
	}
	for k, w := range s.packs {
		if w.Value() == nil {
			delete(s.packs, k)
		}
	}
	s.packs[key] = weak.Make(pk)
	return pk
}

// shared is the shared copy of pk's content, or pk itself when there is none.
func (s *packShares) shared(pk *resource.Pack) *resource.Pack {
	if had := s.get(packKey(pk)); had != nil && had.Checksum() == pk.Checksum() {
		return had
	}
	return pk
}

// sharedCache is the download cache with its packs shared.
type sharedCache struct {
	dir minecraft.DirResourcePackCache
}

// hold keeps the shared pack while the connection of ctx lives.
func hold(ctx context.Context, pk *resource.Pack) {
	context.AfterFunc(ctx, func() { runtime.KeepAlive(pk) })
}

func (c sharedCache) Load(ctx context.Context, key minecraft.ResourcePackCacheKey) (*resource.Pack, error) {
	pk := packShare.get(key)
	if pk == nil {
		var err error
		if pk, err = c.dir.Load(ctx, key); pk == nil || err != nil || !key.Matches(pk) {
			return pk, err
		}
		pk = packShare.add(pk)
	}
	hold(ctx, pk)
	return pk, nil
}

func (c sharedCache) Store(ctx context.Context, key minecraft.ResourcePackCacheKey, pk *resource.Pack) error {
	hold(ctx, packShare.add(pk))
	return c.dir.Store(ctx, key, pk)
}
