package secret

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"agenttricks/internal/failure"
)

// OwnService is the service of ax's own entries. Only these are framed;
// every other entry belongs to a harness, whose format ax never changes.
const OwnService = "ax-account"

const (
	// framePlain starts an entry holding the whole secret in base64.
	framePlain = "ax1:"
	// frameParts starts a header: the number of parts, then the SHA-256 of
	// their joined base64. Part i is the entry <account>#i.
	frameParts = "ax1-parts:"
	// partRoom is the base64 characters one entry holds. security -i takes a
	// line of 4095 bytes and hex doubles the value, which leaves this with
	// room for the command and long names.
	partRoom = 1536
)

// framed keeps ax's own entries as printable base64, split across numbered
// entries when one would not fit. security(1) prints a value with a newline
// or another non-printable byte as hex and cuts a long input line, so a raw
// Codex auth.json could neither be written whole nor read back the same.
type framed struct{ raw keychain }

func partKey(k Key, i int) Key {
	return Key{Service: k.Service, Account: k.Account + "#" + strconv.Itoa(i)}
}

func (f framed) Get(ctx context.Context, k Key) (Secret, error) {
	if k.Service != OwnService {
		return f.raw.Get(ctx, k)
	}
	head, err := f.raw.Get(ctx, k)
	if err != nil {
		return Secret{}, err
	}
	defer head.Wipe()
	if body, ok := bytes.CutPrefix(head.b, []byte(framePlain)); ok {
		return decodeFrame(k, body)
	}
	count, sum, ok := partsHeader(head.b)
	if !ok {
		return New(head.b), nil // written before ax framed its entries
	}
	var joined []byte
	defer func() { clear(joined) }()
	for i := 1; i <= count; i++ {
		part, err := f.raw.Get(ctx, partKey(k, i))
		if errors.Is(err, ErrNotFound) {
			return Secret{}, damaged(k, fmt.Sprintf("part %d of %d is missing", i, count))
		}
		if err != nil {
			return Secret{}, err
		}
		joined = append(joined, part.b...)
		part.Wipe()
	}
	if got := sha256.Sum256(joined); subtle.ConstantTimeCompare(got[:], sum) != 1 {
		return Secret{}, damaged(k, "its parts do not match their checksum")
	}
	return decodeFrame(k, joined)
}

// Put writes the parts before the header that names them, so a header is
// never read with parts it does not count; parts a longer earlier value
// left go last.
func (f framed) Put(ctx context.Context, k Key, s Secret, label string) error {
	if k.Service != OwnService {
		return f.raw.Put(ctx, k, s, label)
	}
	before, err := f.partCount(ctx, k)
	if err != nil {
		return err
	}
	encoded := make([]byte, base64.StdEncoding.EncodedLen(s.Len()))
	defer clear(encoded)
	base64.StdEncoding.Encode(encoded, s.b)
	if len(encoded) <= partRoom {
		value := append([]byte(framePlain), encoded...)
		defer clear(value)
		if err := f.raw.Put(ctx, k, Secret{b: value}, label); err != nil {
			return err
		}
		return f.dropParts(ctx, k, 1, before)
	}
	count := (len(encoded) + partRoom - 1) / partRoom
	for i := range count {
		part := encoded[i*partRoom : min((i+1)*partRoom, len(encoded))]
		if err := f.raw.Put(ctx, partKey(k, i+1), Secret{b: part}, fmt.Sprintf("%s (part %d of %d)", label, i+1, count)); err != nil {
			return err
		}
	}
	sum := sha256.Sum256(encoded)
	header := fmt.Sprintf("%s%d:%x", frameParts, count, sum)
	if err := f.raw.Put(ctx, k, New([]byte(header)), label); err != nil {
		return err
	}
	return f.dropParts(ctx, k, count+1, before)
}

// Delete removes the entry and every part, including parts a header no
// longer counts.
func (f framed) Delete(ctx context.Context, k Key) error {
	if k.Service != OwnService {
		return f.raw.Delete(ctx, k)
	}
	parts, err := f.raw.partIndexes(ctx, k)
	if err != nil {
		return err
	}
	for _, i := range parts {
		if err := f.raw.Delete(ctx, partKey(k, i)); err != nil {
			return err
		}
	}
	return f.raw.Delete(ctx, k)
}

// partCount is the number of parts the entry's header names; 0 for an entry
// in one piece or none.
func (f framed) partCount(ctx context.Context, k Key) (int, error) {
	head, err := f.raw.Get(ctx, k)
	defer head.Wipe()
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	count, _, _ := partsHeader(head.b)
	return count, nil
}

// dropParts deletes parts from first on: every one up to known, then each
// further one found, so parts an interrupted write left are not stranded.
func (f framed) dropParts(ctx context.Context, k Key, first, known int) error {
	// Find the tail before deleting from it, so a retry can still discover
	// every remaining part even if an interrupted write left no header.
	for {
		probe, err := f.raw.Get(ctx, partKey(k, known+1))
		probe.Wipe()
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return err
		}
		known++
	}
	for i := known; i >= first; i-- {
		if err := f.raw.Delete(ctx, partKey(k, i)); err != nil {
			return err
		}
	}
	return nil
}

// partsHeader reads a header; ok is false for anything else.
func partsHeader(value []byte) (count int, sum []byte, ok bool) {
	body, found := bytes.CutPrefix(value, []byte(frameParts))
	if !found {
		return 0, nil, false
	}
	countText, sumText, found := bytes.Cut(body, []byte(":"))
	count, err := strconv.Atoi(string(countText))
	if !found || err != nil || count < 1 {
		return 0, nil, false
	}
	sum, err = hex.DecodeString(string(sumText))
	if err != nil || len(sum) != sha256.Size {
		return 0, nil, false
	}
	return count, sum, true
}

func decodeFrame(k Key, encoded []byte) (Secret, error) {
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(encoded)))
	defer clear(decoded)
	n, err := base64.StdEncoding.Decode(decoded, encoded)
	if err != nil {
		return Secret{}, damaged(k, "it is not the base64 ax writes")
	}
	return New(decoded[:n]), nil
}

func damaged(k Key, why string) error {
	return failure.New("cannot read "+k.String()+" from the secure store", why).
		WithHint("ax account status")
}
