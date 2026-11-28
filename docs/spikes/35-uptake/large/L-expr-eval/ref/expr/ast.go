package expr

// node is an expression tree node.
type node interface{ isNode() }

type numNode struct{ val float64 }
type varNode struct{ name string }
type negNode struct{ x node }
type binNode struct {
	op   byte
	l, r node
}
type callNode struct {
	name string
	args []node
}

func (numNode) isNode()  {}
func (varNode) isNode()  {}
func (negNode) isNode()  {}
func (binNode) isNode()  {}
func (callNode) isNode() {}
