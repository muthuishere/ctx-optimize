package expr

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *parser) isOp(s string) bool { t := p.peek(); return t.kind == tOp && t.text == s }

func (p *parser) fail(t token, msg string) error { return &SyntaxError{Pos: t.pos, Msg: msg} }

// parse parses a whole expression.
func parse(src string) (node, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	n, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, p.fail(t, "unexpected token")
	}
	return n, nil
}

func (p *parser) expr() (node, error) {
	l, err := p.term()
	if err != nil {
		return nil, err
	}
	for p.isOp("+") || p.isOp("-") {
		op := p.next().text[0]
		r, err := p.term()
		if err != nil {
			return nil, err
		}
		l = binNode{op: op, l: l, r: r}
	}
	return l, nil
}

func (p *parser) term() (node, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.isOp("*") || p.isOp("/") {
		op := p.next().text[0]
		r, err := p.unary()
		if err != nil {
			return nil, err
		}
		l = binNode{op: op, l: l, r: r}
	}
	return l, nil
}

func (p *parser) unary() (node, error) {
	if p.isOp("-") {
		p.next()
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return negNode{x}, nil
	}
	return p.power()
}

// power: primary ('^' unary)? ; right associative because the exponent recurses via unary.
func (p *parser) power() (node, error) {
	base, err := p.primary()
	if err != nil {
		return nil, err
	}
	if p.isOp("^") {
		p.next()
		exp, err := p.unary()
		if err != nil {
			return nil, err
		}
		return binNode{op: '^', l: base, r: exp}, nil
	}
	return base, nil
}

func (p *parser) primary() (node, error) {
	t := p.next()
	switch {
	case t.kind == tNum:
		return numNode{t.num}, nil
	case t.kind == tIdent:
		if p.isOp("(") {
			p.next()
			return p.call(t.text)
		}
		return varNode{t.text}, nil
	case t.kind == tOp && t.text == "(":
		n, err := p.expr()
		if err != nil {
			return nil, err
		}
		if c := p.peek(); !(c.kind == tOp && c.text == ")") {
			return nil, p.fail(c, "expected )")
		}
		p.next()
		return n, nil
	}
	return nil, p.fail(t, "unexpected token")
}

func (p *parser) call(name string) (node, error) {
	var args []node
	if p.isOp(")") {
		p.next()
		return callNode{name, args}, nil
	}
	for {
		a, err := p.expr()
		if err != nil {
			return nil, err
		}
		args = append(args, a)
		if p.isOp(",") {
			p.next()
			continue
		}
		if c := p.peek(); !(c.kind == tOp && c.text == ")") {
			return nil, p.fail(c, "expected , or )")
		}
		p.next()
		return callNode{name, args}, nil
	}
}
