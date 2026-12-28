package storage

type TokenDefinition struct {
	// Normalized token value e.g. "interventoria" not "Interventoría"
	// The caller is responsible for normalization before insertion
	Value []byte
	// How many times this token appears in this field of this document
	Frequency uint32
}

type FieldDefinition struct {
	// xxh3 hash of the field name
	Hash uint64
	// Tokens found in this field for this document
	// Caller must deduplicate — one entry per unique token
	// Frequency carries the count of occurrences
	Tokens []*TokenDefinition
	// Total number of tokens in this field for this document
	// Used to update avgdl and store as DocumentLengthEntry
	Length uint32
	// Where the tokens occur, nil to index the field without positions
	Positions *FieldPositions
}

// FieldPositions tells where the tokens of one field of one document occur.
// Both slices hold one entry per occurrence, grouped by token in the order of
// FieldDefinition.Tokens: the first Tokens[0].Frequency entries belong to
// Tokens[0], the next Tokens[1].Frequency to Tokens[1] and so on, each group in
// the order of the text. The tokens must be sorted and unique.
type FieldPositions struct {
	// Index of the occurrence among the tokens of the field
	Positions []uint32
	// Byte offset of the occurrence in the text of the field
	Offsets []uint32
}

type Document struct {
	// External document identifier e.g. "CO1.PCCNTR.123456"
	// Must be unique across the index
	// Will be inserted sorted into DocumentsIds
	Id DocumentId
	// Fields present in this document
	// Fields absent from this slice are treated as empty for this document
	Fields []*FieldDefinition
}
