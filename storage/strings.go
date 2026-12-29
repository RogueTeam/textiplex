package storage

import (
	"bytes"
)

// valueOf is Token.Value, but a token that lies outside of the strings is an error.
func valueOf(token *Token, strings []byte) (value []byte, err error) {
	value = token.Value(strings)
	if uint64(len(value)) != uint64(token.ValueSize) {
		return nil, corruptf("a token has %d bytes from %d on of %d", token.ValueSize, token.ValueOffset, len(strings))
	}
	return value, nil
}

// fieldTokens goes through the tokens that a field has in two storages, in order and
// as if they were in one: the ones with the same value are the same token.
type fieldTokens struct {
	// Tokens that were not visited yet
	A, B Tokens
	// The token it is at, nil in the storage that does not have it, and its value
	TokenA, TokenB *Token
	Value          []byte
	// Which field it is, for whoever visits several of them
	Field int
}

// next moves to the next token. It returns false after the last one.
func (f *fieldTokens) next() (found bool, err error) {
	f.TokenA, f.TokenB = nil, nil
	var valueA, valueB []byte
	if len(f.A.Entries) > 0 {
		f.TokenA = &f.A.Entries[0]
		if valueA, err = valueOf(f.TokenA, f.A.Strings); err != nil {
			return false, err
		}
	}
	if len(f.B.Entries) > 0 {
		f.TokenB = &f.B.Entries[0]
		if valueB, err = valueOf(f.TokenB, f.B.Strings); err != nil {
			return false, err
		}
	}
	if f.TokenA != nil && f.TokenB != nil {
		switch bytes.Compare(valueA, valueB) {
		case -1:
			f.TokenB = nil
		case 1:
			f.TokenA = nil
		}
	}

	if f.TokenB != nil {
		f.Value = valueB
		f.B.Entries = f.B.Entries[1:]
	}
	if f.TokenA != nil {
		f.Value = valueA
		f.A.Entries = f.A.Entries[1:]
	}
	return f.TokenA != nil || f.TokenB != nil, nil
}

// tokensHeap visits the tokens of several fields in the order of their values, which
// is the one of Storage.Strings. The first field is always at the smallest value of
// all, so the fields with the same value come one after the other.
type tokensHeap []*fieldTokens

func newTokensHeap(fields []fieldTokens) (heap tokensHeap, err error) {
	for i := range fields {
		found, err := fields[i].next()
		if err != nil {
			return nil, err
		}
		if found {
			heap = append(heap, &fields[i])
		}
	}
	for i := len(heap)/2 - 1; i >= 0; i-- {
		heap.sink(i)
	}
	return heap, nil
}

// next moves the first field to its next token, or takes it out if it has no more.
func (h *tokensHeap) next() (err error) {
	heap := *h
	found, err := heap[0].next()
	if err != nil {
		return err
	}
	if !found {
		heap[0] = heap[len(heap)-1]
		*h = heap[:len(heap)-1]
	}
	h.sink(0)
	return nil
}

// sink moves the field at i down until none of the ones below it has a smaller value.
func (h tokensHeap) sink(i int) {
	for {
		child := 2*i + 1
		if child >= len(h) {
			return
		}
		if child+1 < len(h) && bytes.Compare(h[child+1].Value, h[child].Value) < 0 {
			child++
		}
		if bytes.Compare(h[i].Value, h[child].Value) <= 0 {
			return
		}
		h[i], h[child] = h[child], h[i]
		i = child
	}
}
