module textiplex

go 1.27.4

require (
	comparison v0.0.0
	github.com/RogueTeam/textiplex/v2 v2.0.0-00010101000000-000000000000
	github.com/zeebo/xxh3 v1.2.0
)

require (
	github.com/RoaringBitmap/roaring/v2 v2.33.3 // indirect
	github.com/alecthomas/participle/v2 v2.1.4 // indirect
	github.com/bits-and-blooms/bitset v1.30.0 // indirect
	github.com/mschoch/smat v0.2.0 // indirect
	github.com/tidwall/btree/v2 v2.0.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace (
	comparison => ../comparison
	github.com/RogueTeam/textiplex/v2 => ../../
)
