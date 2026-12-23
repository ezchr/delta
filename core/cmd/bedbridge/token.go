package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/sandertv/gophertunnel/minecraft/auth"
	"golang.org/x/oauth2"
)

// xboxLogin is the Microsoft login kept in file, refreshed when needed; without a usable one the
// person is asked to log in with a code (printed to w). The file is an oauth2.Token as JSON, the
// same as the earlier bedbridge's token.json. Its contents are never printed.
func xboxLogin(ctx context.Context, file string, w io.Writer) (oauth2.TokenSource, error) {
	if tok := readToken(file, w); tok != nil {
		src := savedSource(file, tok)
		_, err := src.Token()
		if err == nil {
			return src, nil
		}
		if !loginExpired(err) {
			return nil, fmt.Errorf("could not reach Microsoft to refresh the login: %w", err)
		}
		fmt.Fprintln(w, "The saved Microsoft login has expired.")
	}
	fmt.Fprintln(w, "Log in with the Microsoft account you play Bedrock with:")
	tok, err := auth.AndroidConfig.RequestLiveTokenContext(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("microsoft login: %w", err)
	}
	if err := writeToken(file, tok); err != nil {
		fmt.Fprintln(w, "The login could not be saved, the next start asks again:", err)
	}
	return savedSource(file, tok), nil
}

// loginExpired reports whether Microsoft refused the saved login, so only a new one helps (not a
// network or server failure).
func loginExpired(err error) bool {
	var re *oauth2.RetrieveError
	return errors.As(err, &re) && re.ErrorCode == "invalid_grant"
}

// readToken is the token in file, nil without a usable one.
func readToken(file string, w io.Writer) *oauth2.Token {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	tok := new(oauth2.Token)
	if err != nil || json.Unmarshal(b, tok) != nil || tok.RefreshToken == "" {
		fmt.Fprintln(w, "No usable Microsoft login in", file)
		return nil
	}
	return tok
}

// writeToken replaces file with tok.
func writeToken(file string, tok *oauth2.Token) error {
	b, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

func savedSource(file string, tok *oauth2.Token) oauth2.TokenSource {
	return &savingSource{src: auth.AndroidConfig.TokenSource(context.Background(), tok), file: file, last: tok.AccessToken}
}

// savingSource writes every refreshed token to file: Microsoft gives a new refresh token each time.
type savingSource struct {
	mu   sync.Mutex
	src  oauth2.TokenSource
	file string
	last string
}

func (s *savingSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.src.Token()
	if err != nil {
		return nil, err
	}
	if t.AccessToken != s.last {
		if err := writeToken(s.file, t); err != nil {
			fmt.Fprintln(os.Stderr, "bedbridge: the refreshed login could not be saved:", err)
		} else {
			s.last = t.AccessToken
		}
	}
	return t, nil
}
