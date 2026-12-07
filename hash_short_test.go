package gache

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unsafe"
)

// The short-key mixer reads its key with unsafe word loads. It must never read past
// the bytes of the key (a string may end at the edge of a heap object or of a page),
// and it must hash only the key: the bytes that follow it in the same backing array
// are not part of it.
func TestHashShort_ReadsOnlyTheKey(t *testing.T) {
	t.Parallel()

	for n := 2; n <= hashShortTwoWordBytes; n++ {
		buf := make([]byte, hashShortTwoWordBytes*2)
		for i := range buf {
			buf[i] = byte('a' + i)
		}
		// A string aliasing buf, so that the bytes after byte n-1 are in the same
		// allocation and an over-read would see them.
		key := unsafe.String(unsafe.SliceData(buf), n) //nolint:gosec // test-only alias of a slice this test owns

		first := getShardID(key, 0)
		for i := n; i < len(buf); i++ {
			buf[i] ^= 0xff
		}
		if got := getShardID(unsafe.String(unsafe.SliceData(buf), n), 0); got != first {
			t.Errorf("len %d: bytes past the end of the key changed its hash (%#x -> %#x)", n, first, got)
		}
	}
}

// A key and a longer key that starts with it are different keys and hash apart,
// including across the 8/9 and 16/17 byte boundaries where the read width changes.
func TestHashShort_LengthIsMixedIn(t *testing.T) {
	t.Parallel()

	base := "abcdefghijklmnopqrstuvwxyz0123456789"
	seen := make(map[uint64]int, hashShortTwoWordBytes)
	for n := 2; n <= hashShortTwoWordBytes; n++ {
		key := base[:n]
		h := getShardID(key, 0)
		if prev, ok := seen[h]; ok {
			t.Errorf("keys of %d and %d bytes %q share the hash %#x", prev, n, key, h)
		}
		seen[h] = n
	}
}

// Within one length the mixer is a bijection over the key bits for short keys, so
// distinct keys of 2 bytes never collide. (For longer keys the two halves are folded
// together and a collision is only bounded by the 64-bit space; see
// TestGetShardID_ShortKeyDistribution.)
func TestHashShort_TwoByteKeysAreInjective(t *testing.T) {
	t.Parallel()

	seen := make(map[uint64]string, 1<<16)
	buf := make([]byte, 2)
	for i := range 1 << 16 {
		buf[0], buf[1] = byte(i), byte(i>>8)
		key := string(buf)
		h := getShardID(key, 0)
		if prev, ok := seen[h]; ok {
			t.Fatalf("keys %q and %q collide on %#x", prev, key, h)
		}
		seen[h] = key
	}
}

// The hash of a short key spreads keys over the 4096 shards of a cache: the low 12
// bits a shard index uses must be uniform, and two distinct keys must not share the
// whole 64-bit hash, which would also share a bucket slot at every table size.
func TestGetShardID_ShortKeyDistribution(t *testing.T) {
	t.Parallel()

	const (
		keys   = 1 << 17
		shards = 1 << 12
		maxDev = 3 // a shard may hold at most 3x its share of the keys
	)
	rng := rand.New(rand.NewPCG(7, 11))
	buf := make([]byte, hashShortTwoWordBytes)
	counts := make([]int, shards)
	seen := make(map[uint64]string, keys)
	for range keys {
		n := 2 + rng.IntN(hashShortTwoWordBytes-1)
		for i := range n { // n <= len(buf)
			buf[i] = byte(rng.IntN(1 << 8)) //nolint:gosec // G602: n <= len(buf)
		}
		key := string(buf[:n])
		h := getShardID(key, 0)
		if prev, ok := seen[h]; ok {
			if prev != key { // the generator may repeat a key; only distinct keys matter
				t.Fatalf("two distinct keys of 2..%d bytes share the hash %#x: %q and %q", hashShortTwoWordBytes, h, prev, key)
			}
			continue
		}
		seen[h] = key
		counts[h&(shards-1)]++
	}
	mean := keys / shards
	for i, c := range counts {
		if c > maxDev*mean || c*maxDev < mean {
			t.Fatalf("shard %d holds %d keys, want within %dx of the mean %d", i, c, maxDev, mean)
		}
	}
}

// The mixer allocates nothing on the path of every Get and Set.
func TestHashShort_NoAllocs(t *testing.T) {
	for n := 2; n <= hashShortTwoWordBytes; n++ {
		key := strings.Repeat("k", n)
		if got := testing.AllocsPerRun(1000, func() { hashSink = getShardID(key, 0) }); got != 0 {
			t.Errorf("len %d: getShardID allocates %v per op, want 0", n, got)
		}
	}
}
