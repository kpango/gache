package gache

import (
	"math/bits"
	"math/rand/v2"
	"unsafe"
)

const (
	// The byte widths of the unsafe reads: a key of 4..8 bytes is read as two
	// uint32, one of 9..16 as two uint64, and one of 2..3 as a uint16 plus, for 3
	// bytes, the byte that follows it. hashShortTwoWordBytes is the longest key the
	// mixer hashes; 16 bytes is where a key stops fitting in two machine words.
	hashShortMinBytes     = 2
	hashShortNarrowBytes  = 3
	hashShortWordBytes    = 4
	hashShortTwoWordMin   = 8
	hashShortTwoWordBytes = 16
	hashShortSeedMul      = 0x9e3779b97f4a7c15
	hashShortMixMul       = 0xff51afd7ed558ccd
	hashShortLenShift     = 56 // the key length enters the top byte of the word
	hashShortFold         = 32 // folds the high half into the low one, which a shard index reads
	hashShortAvalanche    = 29 // final xor-shift, splitmix64's finalizer
)

// hashShortSeed keys hashShortWord and hashShortTwoWord, drawn once per process
// from math/rand/v2 like xxh3Seed and independently of the maphash seed, so the
// hashes of 2..16 byte keys also differ between processes and cannot be
// precomputed.
//
// The mixer below is not a keyed hash, but it is invertible only with the seed: the
// seed enters each half of the key before the halves are combined, so an attacker
// who does not know hashShortSeed cannot engineer two keys that share a shard or a
// bucket slot any better than by birthday search, the same bound the maphash it
// replaces gives. What it gives up against maphash is the margin of an AES-based
// construction over a multiply/xor/shift one, so keys of 17 bytes and more keep
// maphash (getShardID) and hash_other.go keeps xxh3.
var hashShortSeed = rand.Uint64() //nolint:gosec,gochecknoglobals // G404: a seed for a non-cryptographic hash, not a secret key; process-wide like hashSeed

// hashShortWord returns the hash of a key of 4..8 bytes: two unaligned loads and a
// few ALU ops, small enough to inline into getShardID.
//
// It replaces maphash.String for keys this short because a key's hash is on the
// critical path of every Get and Set: the shard index is derived from it, so its
// latency, not its throughput, is what a lookup pays, and maphash.String spends
// that latency in a call chain into the runtime (rthashString -> memhash ->
// MemHash -> memHashAES) on a key that fits in one register
// (BenchmarkGetShardID, hash_test.go).
//
// The reads never leave the key: the first and the last uint32 of a key of lk bytes
// together cover bytes 0..lk-1.
func hashShortWord(key string, lk uint64) uint64 {
	p := unsafe.Pointer(unsafe.StringData(key))
	return hashShortMix(uint64(*(*uint32)(p)), uint64(*(*uint32)(unsafe.Add(p, lk-hashShortWordBytes))), lk)
}

// hashShortTwoWord returns the hash of a key of 9..16 bytes from its first and last
// uint64, which together cover bytes 0..lk-1.
func hashShortTwoWord(key string, lk uint64) uint64 {
	p := unsafe.Pointer(unsafe.StringData(key))
	return hashShortMix(*(*uint64)(p), *(*uint64)(unsafe.Add(p, lk-hashShortTwoWordMin)), lk)
}

// hashShortNarrow returns the hash of a key of 2..3 bytes, which is too short to
// read a whole word from: it is kept out of hashShortWord's inlining budget, since
// keys that short are the rare case.
func hashShortNarrow(key string, lk uint64) uint64 {
	p := unsafe.Pointer(unsafe.StringData(key))
	lo := uint64(*(*uint16)(p))
	if lk == hashShortNarrowBytes {
		return hashShortMix(lo, uint64(*(*uint8)(unsafe.Add(p, hashShortMinBytes))), lk)
	}
	return hashShortMix(lo, 0, lk)
}

// hashShortMix folds the seed and the length into the two halves of a key and
// avalanches the result. The seed enters before the halves are combined so that the
// combination cannot be inverted, or collided, without it; the length enters before
// the avalanche so that two keys of different lengths never share a hash through the
// overlap of the last read.
func hashShortMix(lo, hi, lk uint64) uint64 {
	seed := hashShortSeed
	w := (lo^seed)*hashShortSeedMul + (hi ^ bits.RotateLeft64(seed, hashShortFold))
	w ^= lk << hashShortLenShift
	w ^= w >> hashShortFold
	w *= hashShortMixMul
	return w ^ (w >> hashShortAvalanche)
}
