package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"filippo.io/age"

	"gosuda.org/dalbang/internal/port"
)

// xTokensFile is the file of the data directory that keeps the newest
// refresh token of the deployment's X account and the bounded history of
// tokens X rotated away from, so the scrubber keeps masking them.
const (
	xTokensFile    = "x-refresh-token.age"
	xTokensHeader  = "b64\n"
	maxKeptXTokens = 64
)

// xTokens keeps the refresh token the deployment's X account posts with,
// together with the recent tokens X replaced on earlier replies, sealed to
// the server's vault identity in the data directory. Before the first reply
// it is the one the operator configured.
type xTokens struct {
	path     string
	identity *age.HybridIdentity
	initial  port.Secret
}

// xTokenStore is where c's X account keeps its refresh token.
func (c config) xTokenStore() xTokens {
	return xTokens{path: filepath.Join(c.DataDir, xTokensFile), identity: c.Vault.identity, initial: c.X.refreshToken}
}

func (t xTokens) PostingRefreshToken(ctx context.Context) (port.Secret, error) {
	all, err := t.AllRefreshTokens(ctx)
	if err != nil {
		return port.Secret{}, err
	}

	if len(all) == 0 {
		return t.initial, nil
	}

	return all[0], nil
}

// AllRefreshTokens returns the current posting refresh token first, followed
// by up to maxKeptXTokens-1 rotated tokens kept from earlier trades.
func (t xTokens) AllRefreshTokens(context.Context) ([]port.Secret, error) {
	sealed, err := os.ReadFile(filepath.Clean(t.path))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		if t.initial.IsZero() {
			return nil, nil
		}

		return []port.Secret{t.initial}, nil
	case err != nil:
		return nil, fmt.Errorf("read the X refresh token: %w", err)
	}

	r, err := age.Decrypt(bytes.NewReader(sealed), t.identity)
	if err != nil {
		return nil, fmt.Errorf("open the X refresh token: %w", err)
	}

	plain, err := io.ReadAll(r)
	defer clear(plain)

	if err != nil {
		return nil, fmt.Errorf("open the X refresh token: %w", err)
	}

	return decodeXTokens(plain, t.initial)
}

func decodeXTokens(plain []byte, initial port.Secret) ([]port.Secret, error) {
	if !bytes.HasPrefix(plain, []byte(xTokensHeader)) {
		out := []port.Secret{port.NewSecret(plain)}

		return appendUniqueSecret(out, initial), nil
	}

	var out []port.Secret

	rest := plain[len(xTokensHeader):]
	for line := range bytes.SplitSeq(rest, []byte("\n")) {
		if len(line) == 0 {
			continue
		}

		raw := make([]byte, base64.RawStdEncoding.DecodedLen(len(line)))
		n, err := base64.RawStdEncoding.Decode(raw, line)
		if err != nil {
			clear(raw)

			return nil, fmt.Errorf("open the X refresh token: %w", err)
		}

		out = appendUniqueSecret(out, port.NewSecret(raw[:n]))
		clear(raw)
	}

	if len(out) == 0 {
		return nil, errors.New("open the X refresh token: empty token ring")
	}

	return appendUniqueSecret(out, initial), nil
}

func appendUniqueSecret(list []port.Secret, s port.Secret) []port.Secret {
	if s.IsZero() || slices.ContainsFunc(list, s.Equal) {
		return list
	}

	if len(list) >= maxKeptXTokens {
		return list
	}

	return append(list, s)
}

// SetPostingRefreshToken prepends token ahead of the recent tokens already
// kept and replaces the file whole, so a crash leaves the old ring or the
// new one, never part of either.
func (t xTokens) SetPostingRefreshToken(ctx context.Context, token port.Secret) error {
	prior, err := t.AllRefreshTokens(ctx)
	if err != nil {
		prior = nil
	}

	ring := make([]port.Secret, 0, min(maxKeptXTokens, 1+len(prior)))
	ring = append(ring, token)

	for _, old := range prior {
		ring = appendUniqueSecret(ring, old)
	}

	var sealed bytes.Buffer

	w, err := age.Encrypt(&sealed, t.identity.Recipient())
	if err != nil {
		return err
	}

	_, writeErr := io.WriteString(w, xTokensHeader)
	for _, item := range ring {
		if writeErr != nil {
			break
		}

		writeErr = item.Use(func(v []byte) error {
			encoded := make([]byte, base64.RawStdEncoding.EncodedLen(len(v))+1)
			base64.RawStdEncoding.Encode(encoded, v)
			encoded[len(encoded)-1] = '\n'
			_, err := w.Write(encoded)
			clear(encoded)

			return err
		})
	}

	if err = errors.Join(writeErr, w.Close()); err != nil {
		return fmt.Errorf("seal the X refresh token: %w", err)
	}

	next := t.path + ".next"
	if err := os.WriteFile(next, sealed.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write the X refresh token: %w", err)
	}

	return os.Rename(next, t.path)
}
