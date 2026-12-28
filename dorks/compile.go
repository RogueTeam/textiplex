package dorks

import (
	"iter"

	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

func TokenizeOrPushValue(tok tokenizer.Tokenizer, value []byte) (seq iter.Seq[*tokenizer.Token]) {
	if tok == nil {
		return func(yield func(*tokenizer.Token) bool) {
			yield(&tokenizer.Token{Value: value})
		}
	}
	return tok(value)
}

func PickTokenizer(defTokenizer tokenizer.Tokenizer, fieldsTokenizer map[uint64]tokenizer.Tokenizer, fieldHash uint64) (toknizer tokenizer.Tokenizer) {
	if fieldsTokenizer != nil {
		if ft, ok := fieldsTokenizer[fieldHash]; ok {
			return ft
		}
	}

	if defTokenizer == nil {
		return keyword.Tokenizer
	}
	return defTokenizer
}

const AllFieldNone = 0

func prepareSimpleQuery(allField uint64, defTokenizer tokenizer.Tokenizer, fieldsTokenizer map[uint64]tokenizer.Tokenizer, op query.JoinOperator, dorks []*Dork) (q *query.SimpleQuery) {
	q = &query.SimpleQuery{Operator: op}
	for _, dork := range dorks {
		// The clause bucket is chosen once per dork. Analysis happens for every
		// bucket, Musts included: the index stores analyzed tokens, so an
		// unanalyzed term misses the index, and for a Must that makes
		// FilterDocuments clear the entire result set.
		var targetClause *query.Clause
		switch dork.Operator {
		case OperatorMust:
			targetClause = &q.Musts
		case OperatorMustNot:
			targetClause = &q.MustNots
		default: // OperatorNone
			targetClause = &q.Shoulds
		}

		var boost float32
		if dork.Boost != nil {
			boost = *dork.Boost
		} else {
			boost = 1.0
		}

		var fuzzy int
		if dork.Fuzzy != nil {
			fuzzy = *dork.Fuzzy
		}

		// Past these are the keywords of this dork
		keywords, fieldKeywords := len(targetClause.Keywords), len(targetClause.FieldKeywords)

		// 1. Bare keyword (no field, no value): free text, analyzed with the
		//    default tokenizer and expanded into one entry per produced term.
		//    Pinned to allField it is analyzed with that field's tokenizer, as
		//    "allField:keyword" would be: the field's tokens were indexed with
		//    it, so the default tokenizer could miss them (a keyword-tokenized
		//    id split into words, a numeric field never matching at all).
		if dork.Match == nil {
			if allField != 0 {
				for token := range PickTokenizer(defTokenizer, fieldsTokenizer, allField)([]byte(dork.Keyword)) {
					targetClause.FieldKeyword(allField, token.Value, boost, fuzzy)
				}
			} else {
				for token := range TokenizeOrPushValue(defTokenizer, []byte(dork.Keyword)) {
					targetClause.Keyword(token.Value, boost, fuzzy)
				}
			}
		} else {
			fieldHash := xxh3.HashString(string(dork.Keyword))
			match := dork.Match

			// 2. Structured values are NEVER analyzed: numbers and dates are
			//    sortable-encoded, and any range keeps its literal bound.
			tokenizer := PickTokenizer(defTokenizer, fieldsTokenizer, fieldHash)
			for tok := range tokenizer([]byte(match.Value)) {
				switch match.Operator {
				case MatchOperatorNone:
					targetClause.FieldKeyword(fieldHash, tok.Value, boost, fuzzy)
				case MatchOperatorGreater:
					targetClause.FieldRange(fieldHash, tok.Value, nil, query.RangeCaptureModeRight, boost)
				case MatchOperatorGreaterEqual:
					targetClause.FieldRange(fieldHash, tok.Value, nil, query.RangeCaptureModeBoth, boost)
				case MatchOperatorLess:
					targetClause.FieldRange(fieldHash, nil, tok.Value, query.RangeCaptureModeLeft, boost)
				case MatchOperatorLessEqual:
					targetClause.FieldRange(fieldHash, nil, tok.Value, query.RangeCaptureModeBoth, boost)
				}
			}
		}

		// 3. A value of several terms is also a phrase, which ranks the documents
		//    where they are together first. It changes no match: every term is
		//    still a keyword of its own. MustNots do not score, so they need none.
		if dork.Operator == OperatorMustNot {
			continue
		}
		if added := targetClause.Keywords[keywords:]; len(added) > 1 {
			terms := make([][]byte, len(added))
			for i := range added {
				terms[i] = added[i].Value
			}
			targetClause.Phrase(0, terms, boost)
		}
		if added := targetClause.FieldKeywords[fieldKeywords:]; len(added) > 1 {
			terms := make([][]byte, len(added))
			for i := range added {
				terms[i] = added[i].Value.Value
			}
			targetClause.Phrase(added[0].FieldHash, terms, boost)
		}
	}

	return q
}

// The all field permits dorks to focus search on a specific field when keywords are
// received without field
func (q *Query) Compile(allField uint64, defTokenizer tokenizer.Tokenizer, fieldsTokenizer map[uint64]tokenizer.Tokenizer) (qs []*query.SimpleQuery) {
	if len(q.Dorks) == 0 && len(q.Joined) == 0 {
		return
	}

	qsLength := len(q.Joined)
	if len(q.Dorks) > 0 {
		qsLength++
	}

	qs = make([]*query.SimpleQuery, 0, qsLength)
	if len(q.Dorks) > 0 {
		qs = append(qs, prepareSimpleQuery(allField, defTokenizer, fieldsTokenizer, query.JoinOperatorNone, q.Dorks))
	}

	for _, sub := range q.Joined {
		var dorks []*Dork
		var operator query.JoinOperator
		switch {
		case sub.AndQuery != nil:
			dorks = sub.AndQuery
			operator = query.JoinOperatorAnd
		case sub.AndNotQuery != nil:
			dorks = sub.AndNotQuery
			operator = query.JoinOperatorAndNot
		case sub.OrQuery != nil:
			dorks = sub.OrQuery
			operator = query.JoinOperatorOr
		}

		qs = append(qs, prepareSimpleQuery(allField, defTokenizer, fieldsTokenizer, operator, dorks))
	}
	return qs
}
