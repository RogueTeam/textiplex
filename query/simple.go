package query

type JoinOperator uint8

const (
	JoinOperatorNone JoinOperator = iota
	JoinOperatorAnd
	JoinOperatorAndNot
	JoinOperatorOr
)

type SimpleQuery struct {
	// Or is used to concat more than one
	// Simple Query in chain as OR
	// like +id:1 OR +id:2
	// The output of the previous query will the values of id:1 + id:2 which was not possible in previous examples
	Operator JoinOperator
	Shoulds  Clause
	Musts    Clause
	// Must not will not make use of boost
	MustNots Clause
}
