package lexer

import "fmt"

type TokenKind int

const (
	EOF TokenKind = iota
	COMMENT
	WHITESPACE
	COLON
	INDENTATION

	INSTRUCTION
	ARGUMENT
	ARGUMENT_BLOCK
	ARGUMENT_ELEMENT
)

type Token struct {
	Kind  TokenKind
	Value string
}

func NewToken(kind TokenKind, value string) Token {
	return Token{kind, value}
}

func (token Token) isOneOf(expectedTokenKinds ...TokenKind) bool {
	for _, expected := range expectedTokenKinds {
		if token.Kind == expected {
			return true
		}
	}
	return false
}

func (token Token) Debug() {
	if token.Kind == INDENTATION {
		fmt.Printf("%s", TokenKindString(token.Kind))
	} else if token.Kind == INSTRUCTION {
		fmt.Printf("%s (%s): ", TokenKindString(token.Kind), token.Value)
	} else {
		fmt.Printf("%s (%s)\n", TokenKindString(token.Kind), token.Value)
	}
}

func TokenKindString(kind TokenKind) string {
	switch kind {
	case EOF:
		return "EOF"
	case COMMENT:
		return "# "
	case WHITESPACE:
		return " "
	case INDENTATION:
		return "--->"
	case COLON:
		return ":"
	case INSTRUCTION:
		return "instruction"
	case ARGUMENT:
		return "arg"
	case ARGUMENT_BLOCK:
		return "arg-block"
	case ARGUMENT_ELEMENT:
		return "arg-elem"
	default:
		return fmt.Sprintf("unknown(%d)", kind)
	}

}
