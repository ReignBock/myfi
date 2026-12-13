package secret

import (
	"bytes"
	"testing"
)

func testKey() []byte { return bytes.Repeat([]byte{7}, 32) }

func newBox(t *testing.T) *Box {
	t.Helper()
	b, err := New(testKey())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealOpen(t *testing.T) {
	b := newBox(t)
	plain := []byte("https://user:pass@bridge.example.com/simplefin")
	sealed := b.Seal(plain, "simplefin:42")
	if bytes.Contains(sealed, plain) {
		t.Fatal("sealed output contains the plain text")
	}
	got, err := b.Open(sealed, "simplefin:42")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Errorf("Open = %q, want %q", got, plain)
	}
}

func TestOpenWrongAAD(t *testing.T) {
	b := newBox(t)
	sealed := b.Seal([]byte("value"), "simplefin:1")
	if _, err := b.Open(sealed, "simplefin:2"); err == nil {
		t.Fatal("Open with another connection id succeeded")
	}
}

func TestOpenWrongKey(t *testing.T) {
	sealed := newBox(t).Seal([]byte("value"), "simplefin:1")
	other, err := New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(sealed, "simplefin:1"); err == nil {
		t.Fatal("Open with another key succeeded")
	}
}

func TestOpenTampered(t *testing.T) {
	b := newBox(t)
	sealed := b.Seal([]byte("value"), "simplefin:1")
	sealed[len(sealed)-1] ^= 1
	if _, err := b.Open(sealed, "simplefin:1"); err == nil {
		t.Fatal("Open of tampered data succeeded")
	}
}

func TestOpenTooShort(t *testing.T) {
	b := newBox(t)
	for _, n := range []int{0, 1, 11, 12, 27} {
		if _, err := b.Open(make([]byte, n), "simplefin:1"); err == nil {
			t.Errorf("Open of %d bytes succeeded", n)
		}
	}
	if _, err := b.Open(nil, "simplefin:1"); err == nil {
		t.Error("Open of nil succeeded")
	}
}

func TestSealNonceDiffers(t *testing.T) {
	b := newBox(t)
	a := b.Seal([]byte("value"), "simplefin:1")
	c := b.Seal([]byte("value"), "simplefin:1")
	if bytes.Equal(a, c) {
		t.Fatal("two seals of the same input are equal")
	}
}

func TestSealEmpty(t *testing.T) {
	b := newBox(t)
	got, err := b.Open(b.Seal(nil, "x"), "x")
	if err != nil || len(got) != 0 {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Errorf("New accepted a %d-byte key", n)
		}
	}
}
