package storage

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"slices"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/pointers"
)

// Handles merges between storages
type Merger struct {
	// Deprecated: a merge does not need temporary files. It is ignored.
	TempDir string
	// Never replace an existing file at the output name: Merge fails with an
	// error matching os.ErrExist instead.
	NoReplace bool
}

const (
	// Of each one of the tables that are written at the same time
	mergeBufferSize = 1 << 20
	// The tokens of all the fields are written at the same time too, so they share one
	// of those. This is the least that each field gets
	minTokensBufferSize = 4 << 10
)

// mergedField is a field of the output: what each storage has of it, and its place.
type mergedField struct {
	// An empty field if the storage does not have it
	A, B   *Field
	Header FieldHeader
	// Where the header is in the file, and where the tokens are
	Offset, TokensOffset int64
	// Of the next token to write
	PostingListIndex, FrequenciesIndex uint64
	TokensW                            *bufio.Writer
}

type MergeContext struct {
	// Documents of A, which go before the ones of B
	DocumentOffset                                uint32
	Buffer                                        [8]byte
	CachedBitmapChunk                             [OffsetBitmapCachedSize]uint32
	ReusableBitmap, BitmapForPostingListRetrieval roaring.Bitmap

	// Every table is written at its own place in the file. The three of the positions
	// are nil when neither storage has them
	FrequenciesW, FieldsW                 *bufio.Writer
	PositionBlocksW, PositionsW, OffsetsW *bufio.Writer
	PostingHeadersW, PostingDataW         *bufio.Writer
	// Block of the next token frequency, written once it is full
	PositionBlock PositionBlock
	// The ones that are being written. Here they are only one for all the tokens, because
	// what goes to a writer is taken as something that stays in the heap
	PostingHeader PostingListHeader
	Token         Token
	// Written so far
	FrequenciesCount, PositionsCount, PostingDataSize uint64
}

// writeFrequencies writes the frequencies of token, one of s, with the indexes that its
// documents have in the output: offset more than in s. Then it writes its positions.
func writeFrequencies(ctx *MergeContext, s *Storage, offset uint32, token *Token) (err error) {
	freqs, err := s.frequenciesOf(token)
	if err != nil {
		return err
	}
	documents := uint32(len(s.DocumentsIds))
	for i := range freqs {
		if freqs[i].DocumentIndex >= documents {
			return corruptf("token %q references document %d of %d", token.Value(s.Strings), freqs[i].DocumentIndex, documents)
		}
	}

	if offset == 0 {
		if len(freqs) > 0 {
			_, err = ctx.FrequenciesW.Write(pointers.UnsafeSliceBytes(freqs))
			if err != nil {
				return fmt.Errorf("failed to write token frequencies: %w", err)
			}
		}
	} else {
		for i := range freqs {
			binary.NativeEndian.PutUint32(ctx.Buffer[:4], offset+freqs[i].DocumentIndex)
			binary.NativeEndian.PutUint32(ctx.Buffer[4:], freqs[i].Frequency)
			_, err = ctx.FrequenciesW.Write(ctx.Buffer[:])
			if err != nil {
				return fmt.Errorf("failed to write token frequency: %w", err)
			}
		}
	}
	if err = writePositions(ctx, s, token, freqs); err != nil {
		return err
	}
	ctx.FrequenciesCount += uint64(len(freqs))
	return nil
}

// writePositions writes the positions of token, whose frequencies in s are
// freqs and were just written. They are copied as they are, since a position
// does not depend on the index of its document; only the blocks that locate
// them are new, because the token frequencies end up at another index.
func writePositions(ctx *MergeContext, s *Storage, token *Token, freqs TokenFrequencies) (err error) {
	if ctx.PositionsW == nil || len(freqs) == 0 {
		return nil
	}

	// A storage without positions merged into one with them only leaves its bits
	// of the mask unset.
	hasPositions := len(s.PositionBlocks) > 0
	var start uint64
	if hasPositions {
		start = s.positionsStart(token.FrequenciesIndex)
	}
	end := start
	for i := range freqs {
		written := ctx.FrequenciesCount + uint64(i)
		if hasPositions {
			index := token.FrequenciesIndex + uint64(i)
			block := &s.PositionBlocks[index/FrequenciesPerBlock]
			if index%FrequenciesPerBlock == 0 && block.Start != end {
				return corruptf("token %q positions start at %d instead of %d", token.Value(s.Strings), block.Start, end)
			}
			if block.Mask>>(index%FrequenciesPerBlock)&1 != 0 {
				ctx.PositionBlock.Mask |= 1 << (written % FrequenciesPerBlock)
				end += uint64(freqs[i].Frequency)
			}
		}

		if (written+1)%FrequenciesPerBlock == 0 {
			_, err = ctx.PositionBlocksW.Write(pointers.UnsafeValueBytes(&ctx.PositionBlock))
			if err != nil {
				return fmt.Errorf("failed to write position block: %w", err)
			}
			ctx.PositionBlock = PositionBlock{Start: ctx.PositionsCount + end - start}
		}
	}
	if start == end {
		return nil
	}
	if end < start || end > uint64(len(s.Positions)) || end > uint64(len(s.Offsets)) {
		return corruptf("token %q positions [%d, %d) outside %d entries", token.Value(s.Strings), start, end, len(s.Positions))
	}

	_, err = ctx.PositionsW.Write(pointers.UnsafeSliceBytes(s.Positions[start:end]))
	if err != nil {
		return fmt.Errorf("failed to write positions: %w", err)
	}
	_, err = ctx.OffsetsW.Write(pointers.UnsafeSliceBytes(s.Offsets[start:end]))
	if err != nil {
		return fmt.Errorf("failed to write offsets: %w", err)
	}
	ctx.PositionsCount += end - start
	return nil
}

// writeDocumentLengths writes the document lengths of field, one of s, with the
// indexes that the documents have in the output: offset more than in s.
func writeDocumentLengths(ctx *MergeContext, s *Storage, offset uint32, field *Field) (err error) {
	documents := uint32(len(s.DocumentsIds))
	for i := range field.DocumentLengths {
		entry := &field.DocumentLengths[i]
		if entry.Index >= documents {
			return corruptf("document length %d references document %d of %d", i, entry.Index, documents)
		}
		binary.NativeEndian.PutUint32(ctx.Buffer[:4], offset+entry.Index)
		binary.NativeEndian.PutUint32(ctx.Buffer[4:], entry.Length)
		_, err = ctx.FieldsW.Write(ctx.Buffer[:])
		if err != nil {
			return fmt.Errorf("failed to write document length: %w", err)
		}
	}
	return nil
}

// Merge merges storages A and B into the file name; B's documents follow A's.
// Document ids should not collide in both storage
// otherwise undefined behavior will ocurr
//
// If only one of them has positions its documents keep them, and the documents
// of the other one simply have none.
//
// The memory it takes does not depend on the size of the storages: the tokens are
// counted before anything is written, so every table has its place in the file from
// the beginning, and nothing has to be remembered about each token or document.
//
// The output is written under a temporary name next to name and only renamed
// into place once it is complete and synced, so name never holds a partial
// file and a failure leaves any existing file at name untouched. Damaged
// inputs make Merge return an error wrapping ErrCorrupt rather than panic or
// silently drop postings.
func (m *Merger) Merge(name string, a, b *Storage) (err error) {
	totalDocuments := uint64(len(a.DocumentsIds)) + uint64(len(b.DocumentsIds))
	if totalDocuments > MaxDocuments {
		return fmt.Errorf("%w: merging %d documents", ErrTooManyDocuments, totalDocuments)
	}

	// Phase 1, size everything up: how many tokens each field has, which is the only
	// thing that A and B do not say, and with it where every table goes
	totalFrequencies := uint64(len(a.TokenFrequencies)) + uint64(len(b.TokenFrequencies))
	totalPositions := uint64(len(a.Positions)) + uint64(len(b.Positions))
	frequenciesOffset := int64(HeaderSize) + int64(totalDocuments)*int64(DocumentIdSize)
	blocksOffset := frequenciesOffset + int64(totalFrequencies)*int64(TokenFrequencyEntrySize)
	positionsOffset := blocksOffset
	if totalPositions > 0 {
		positionsOffset += int64((totalFrequencies+FrequenciesPerBlock-1)/FrequenciesPerBlock) * int64(PositionBlockSize)
	}
	offsetsOffset := positionsOffset + int64(totalPositions)*4
	fieldsOffset := offsetsOffset + int64(totalPositions)*4

	hashes := slices.Concat(a.Fields.SortedFields(), b.Fields.SortedFields())
	slices.Sort(hashes)
	hashes = slices.Compact(hashes)
	fields := make([]mergedField, len(hashes))
	var totalPostingLists uint64
	for i, hash := range hashes {
		field := &fields[i]
		fieldA, foundA := a.Fields.Map[hash]
		fieldB, foundB := b.Fields.Map[hash]
		field.A, field.B = cmp.Or(fieldA, &Field{}), cmp.Or(fieldB, &Field{})
		field.Header = FieldHeader{
			Hash:                 hash,
			TotalDocumentsLength: field.A.TotalDocumentsLength + field.B.TotalDocumentsLength,
			DocumentLengthCount:  uint64(len(field.A.DocumentLengths)) + uint64(len(field.B.DocumentLengths)),
		}
		switch {
		case !foundB:
			field.Header.AvgDocumentLength = fieldA.AvgDocumentLength
		case !foundA:
			field.Header.AvgDocumentLength = fieldB.AvgDocumentLength
		case field.Header.DocumentLengthCount > 0:
			// Without any length it stays 0: 0/0 = NaN would make every BM25 score in
			// the field NaN. BuildFrom stores 0 here too.
			field.Header.AvgDocumentLength = float32(float64(field.Header.TotalDocumentsLength) / float64(field.Header.DocumentLengthCount))
		}

		tokens := fieldTokens{A: field.A.Tokens, B: field.B.Tokens}
		for {
			found, err := tokens.next()
			if err != nil {
				return fmt.Errorf("field %d: %w", hash, err)
			}
			if !found {
				break
			}
			field.Header.TokenCount++
		}
		totalPostingLists += field.Header.TokenCount

		field.Offset = fieldsOffset
		field.TokensOffset = field.Offset + int64(FieldHeaderSize) + int64(field.Header.DocumentLengthCount)*int64(DocumentLengthEntrySize)
		fieldsOffset = field.TokensOffset + int64(field.Header.TokenCount)*int64(TokenSize)
	}
	postingHeadersOffset := fieldsOffset
	postingDataOffset := postingHeadersOffset + int64(totalPostingLists)*int64(PostingListHeaderSize)

	af, err := createAtomic(name, m.NoReplace)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer af.Abort()
	writerAt := func(offset int64) *bufio.Writer {
		return bufio.NewWriterSize(io.NewOffsetWriter(af.File, offset), mergeBufferSize)
	}
	ctx := MergeContext{
		DocumentOffset:  uint32(len(a.DocumentsIds)),
		FrequenciesW:    writerAt(frequenciesOffset),
		FieldsW:         writerAt(0), // every field sets its place
		PostingHeadersW: writerAt(postingHeadersOffset),
		PostingDataW:    writerAt(postingDataOffset),
	}
	if totalPositions > 0 {
		ctx.PositionBlocksW = writerAt(blocksOffset)
		ctx.PositionsW = writerAt(positionsOffset)
		ctx.OffsetsW = writerAt(offsetsOffset)
	}

	// Phase 2, write the document ids, and then everything but the tokens, field by
	// field
	documentsOffset := int64(HeaderSize)
	for _, s := range []*Storage{a, b} {
		if len(s.DocumentsIds) > 0 {
			n, err := af.File.WriteAt(pointers.UnsafeSliceBytes(s.DocumentsIds), documentsOffset)
			if err != nil {
				return fmt.Errorf("failed to write document ids: %w", err)
			}
			documentsOffset += int64(n)
		}
	}

	var postingLists uint64
	for i := range fields {
		field := &fields[i]
		field.PostingListIndex, field.FrequenciesIndex = postingLists, ctx.FrequenciesCount
		postingLists += field.Header.TokenCount

		tokens := fieldTokens{A: field.A.Tokens, B: field.B.Tokens}
		for {
			found, err := tokens.next()
			if err != nil {
				return fmt.Errorf("field %d: %w", field.Header.Hash, err)
			}
			if !found {
				break
			}
			// A goes first, so the documents of the token stay in order
			before := ctx.FrequenciesCount
			if tokens.TokenA != nil {
				if err = writeFrequencies(&ctx, a, 0, tokens.TokenA); err != nil {
					return fmt.Errorf("storage A: field %d: %w", field.Header.Hash, err)
				}
			}
			if tokens.TokenB != nil {
				if err = writeFrequencies(&ctx, b, ctx.DocumentOffset, tokens.TokenB); err != nil {
					return fmt.Errorf("storage B: field %d: %w", field.Header.Hash, err)
				}
			}
			if ctx.FrequenciesCount-before > totalDocuments || ctx.FrequenciesCount > totalFrequencies {
				return corruptf("field %d: token %q has more frequencies than there are", field.Header.Hash, tokens.Value)
			}

			ctx.PostingHeader.Offset = ctx.PostingDataSize
			if tokens.TokenB == nil {
				// Copied verbatim: A's document indexes do not change. Decode it once
				// anyway so a damaged posting list is reported, not propagated.
				index := int64(tokens.TokenA.PostingListIndex)
				data, err := a.PostingLists.data(index)
				if err != nil {
					return fmt.Errorf("storage A: field %d: %w", field.Header.Hash, err)
				}
				if err = a.PostingLists.Bitmap(index, &ctx.BitmapForPostingListRetrieval); err != nil {
					return fmt.Errorf("storage A: field %d: %w", field.Header.Hash, err)
				}
				ctx.PostingHeader.Length = uint64(len(data))
				_, err = ctx.PostingDataW.Write(data)
				if err != nil {
					return fmt.Errorf("failed to write posting list: %w", err)
				}
			} else {
				ctx.ReusableBitmap.Clear()
				if tokens.TokenA != nil {
					if err = a.PostingLists.Bitmap(int64(tokens.TokenA.PostingListIndex), &ctx.BitmapForPostingListRetrieval); err != nil {
						return fmt.Errorf("storage A: field %d: %w", field.Header.Hash, err)
					}
					ctx.ReusableBitmap.Or(&ctx.BitmapForPostingListRetrieval)
				}
				if err = b.PostingLists.Bitmap(int64(tokens.TokenB.PostingListIndex), &ctx.BitmapForPostingListRetrieval); err != nil {
					return fmt.Errorf("storage B: field %d: %w", field.Header.Hash, err)
				}
				addOffsetFrom(&ctx, &ctx.ReusableBitmap, &ctx.BitmapForPostingListRetrieval)
				ctx.PostingHeader.Length = ctx.ReusableBitmap.GetSerializedSizeInBytes()
				_, err = ctx.ReusableBitmap.WriteTo(ctx.PostingDataW)
				if err != nil {
					return fmt.Errorf("failed to write posting list: %w", err)
				}
			}
			ctx.PostingDataSize += ctx.PostingHeader.Length
			_, err = ctx.PostingHeadersW.Write(pointers.UnsafeValueBytes(&ctx.PostingHeader))
			if err != nil {
				return fmt.Errorf("failed to write posting list header: %w", err)
			}
		}

		field.Header.TotalTokenFrequencies = ctx.FrequenciesCount - field.FrequenciesIndex
		ctx.FieldsW.Reset(io.NewOffsetWriter(af.File, field.Offset))
		_, err = ctx.FieldsW.Write(pointers.UnsafeValueBytes(&field.Header))
		if err != nil {
			return fmt.Errorf("failed to write field header: %w", err)
		}
		if err = writeDocumentLengths(&ctx, a, 0, field.A); err != nil {
			return fmt.Errorf("storage A: field %d: %w", field.Header.Hash, err)
		}
		if err = writeDocumentLengths(&ctx, b, ctx.DocumentOffset, field.B); err != nil {
			return fmt.Errorf("storage B: field %d: %w", field.Header.Hash, err)
		}
		if err = ctx.FieldsW.Flush(); err != nil {
			return fmt.Errorf("failed to flush document lengths: %w", err)
		}
	}

	// The tables were given their places before writing them: they have to be full
	if ctx.FrequenciesCount != totalFrequencies || ctx.PositionsCount != totalPositions {
		return corruptf("tokens reference %d of %d token frequencies and %d of %d positions",
			ctx.FrequenciesCount, totalFrequencies, ctx.PositionsCount, totalPositions)
	}
	writers := []*bufio.Writer{ctx.FrequenciesW, ctx.PostingHeadersW}
	if totalPositions > 0 {
		if ctx.FrequenciesCount%FrequenciesPerBlock != 0 {
			_, err = ctx.PositionBlocksW.Write(pointers.UnsafeValueBytes(&ctx.PositionBlock))
			if err != nil {
				return fmt.Errorf("failed to write last position block: %w", err)
			}
		}
		writers = append(writers, ctx.PositionBlocksW, ctx.PositionsW, ctx.OffsetsW)
	}

	// Phase 3, write the strings after the posting lists, and the tokens, which have to
	// say where their values are there. The strings of all the fields are together and
	// in order, so now the fields are visited all at the same time.
	stringsW := ctx.PostingDataW
	visited := make([]fieldTokens, len(fields))
	for i := range fields {
		field := &fields[i]
		visited[i] = fieldTokens{A: field.A.Tokens, B: field.B.Tokens, Field: i}
		field.TokensW = bufio.NewWriterSize(io.NewOffsetWriter(af.File, field.TokensOffset), max(minTokensBufferSize, mergeBufferSize/len(fields)))
		writers = append(writers, field.TokensW)
	}
	heap, err := newTokensHeap(visited)
	if err != nil {
		return err
	}
	var stringsSize, valueOffset uint64
	var previous []byte
	for len(heap) > 0 {
		tokens := heap[0]
		switch bytes.Compare(tokens.Value, previous) {
		case -1:
			return corruptf("field %d: tokens not sorted at %q", hashes[tokens.Field], tokens.Value)
		case 1:
			valueOffset = stringsSize
			stringsSize += uint64(len(tokens.Value))
			if stringsSize > uint64(len(a.Strings))+uint64(len(b.Strings)) {
				return corruptf("field %d: token %q is not in the strings by itself", hashes[tokens.Field], tokens.Value)
			}
			_, err = stringsW.Write(tokens.Value)
			if err != nil {
				return fmt.Errorf("failed to write strings: %w", err)
			}
			previous = tokens.Value
		}

		field := &fields[tokens.Field]
		token := &ctx.Token
		*token = Token{
			ValueOffset:      valueOffset,
			ValueSize:        uint32(len(tokens.Value)),
			PostingListIndex: field.PostingListIndex,
			FrequenciesIndex: field.FrequenciesIndex,
		}
		if tokens.TokenA != nil {
			token.FrequencyCount += tokens.TokenA.FrequencyCount
		}
		if tokens.TokenB != nil {
			token.FrequencyCount += tokens.TokenB.FrequencyCount
		}
		field.PostingListIndex++
		field.FrequenciesIndex += uint64(token.FrequencyCount)
		_, err = field.TokensW.Write(pointers.UnsafeValueBytes(token))
		if err != nil {
			return fmt.Errorf("failed to write token: %w", err)
		}
		if err = heap.next(); err != nil {
			return err
		}
	}
	for _, w := range append(writers, stringsW) {
		if err = w.Flush(); err != nil {
			return fmt.Errorf("failed to flush tables: %w", err)
		}
	}

	// Phase 4, the header and the footer
	header := Header{
		Magic:                     MagicNumber,
		Version:                   CurrentVersion,
		TotalDocuments:            uint32(totalDocuments),
		FieldCount:                uint64(len(fields)),
		TotalPostingLists:         totalPostingLists,
		TotalPostingListsDataSize: ctx.PostingDataSize,
		TotalTokenFrequencies:     totalFrequencies,
		TotalPositions:            totalPositions,
		TotalStringsSize:          stringsSize,
	}
	_, err = af.File.WriteAt(pointers.UnsafeValueBytes(&header), 0)
	if err != nil {
		return fmt.Errorf("failed to write header: %w ", err)
	}

	if err = appendFooter(af.File); err != nil {
		return err
	}
	if err = af.Commit(); err != nil {
		return fmt.Errorf("failed to commit %s: %w", name, err)
	}
	return nil
}
