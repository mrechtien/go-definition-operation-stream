package lexer

import (
	"fmt"
	"regexp"
	"strings"
)

type matchHandler func(lexer *lexer, regex *regexp.Regexp)

type matcher struct {
	regex   *regexp.Regexp
	handler matchHandler
}

type lexer struct {
	source   string
	matcher  []matcher
	Tokens   []Token
	position int
}

func (lexer *lexer) advance(amount int) {
	lexer.position += amount
}

func (lexer *lexer) at(position int) byte {
	return lexer.source[position]
}

func (lexer *lexer) isEof() bool {
	return lexer.position >= len(lexer.source)
}

func (lexer *lexer) remainder() string {
	return lexer.source[lexer.position:]
}

func (lexer *lexer) push(token Token) {
	lexer.Tokens = append(lexer.Tokens, token)
}

func Tokenize(source string) []Token {
	lexer := createLexer(source)

	for !lexer.isEof() {
		isMatch := false

		for _, matcher := range lexer.matcher {
			location := matcher.regex.FindStringIndex(lexer.remainder())
			if location != nil && location[0] == 0 {
				matcher.handler(lexer, matcher.regex)
				isMatch = true
				break
			}
		}
		// handle unrecognized data
		if !isMatch {
			panic(fmt.Sprintf("Lexer error at position [%d], remaining: %s", lexer.position, lexer.remainder()))
		}

	}

	lexer.push(Token{EOF, "EOF"})
	return lexer.Tokens
}

func createLexer(source string) *lexer {
	return &lexer{
		position: 0,
		source:   source,
		Tokens:   make([]Token, 0),
		matcher: []matcher{
			// comments and empty lines
			{regexp.MustCompile(`(\s+)?(#.*)?\n`), skipHandler},
			// indentation
			{regexp.MustCompile(`\s{4}`), defaultHandler(INDENTATION, TokenKindString(INDENTATION))},
			// leading/in between/trailing spaces
			{regexp.MustCompile(`\s{1}`), skipHandler},
			// commands
			{regexp.MustCompile(`([a-zA-Z0-9][a-zA-Z0-9_\-.]+)([^:])`), commandHandler},
			// empty argument
			{regexp.MustCompile(`:(\s+)?\n`), skipHandler},
			// argument element (one per line)
			{regexp.MustCompile(`(-)(\s+)?(.*)(\s+)?\n`), argumentElementHandler},
			// argument blocks (multi-line)
			{regexp.MustCompile(`(?s):(\s+)?(""")(.*)(""")(\s+)?\n`), argumentBlockHandler},
			// argument (single line)
			{regexp.MustCompile(`:(\s+)?([^\n]+)?(\s+)?\n`), argumentHandler},
		},
	}
}

func skipHandler(lexer *lexer, regex *regexp.Regexp) {
	match := regex.FindStringIndex(lexer.remainder())
	lexer.advance(match[1])
}

func defaultHandler(kind TokenKind, value string) matchHandler {
	return func(lexer *lexer, regex *regexp.Regexp) {
		lexer.advance(len(value))
		lexer.push(NewToken(kind, value))
	}
}

func commandHandler(lexer *lexer, regex *regexp.Regexp) {
	match := regex.FindStringIndex(lexer.remainder())
	value := lexer.remainder()[match[0]:match[1]]

	lexer.advance(match[1])
	lexer.push(NewToken(INSTRUCTION, value))
}

func argumentHandler(lexer *lexer, regex *regexp.Regexp) {
	match := regex.FindStringIndex(lexer.remainder())
	value := lexer.remainder()[match[0]+1 : match[1]]

	lexer.advance(match[1])
	lexer.push(NewToken(ARGUMENT, strings.TrimSpace(value)))
}

func argumentBlockHandler(lexer *lexer, regex *regexp.Regexp) {
	match := regex.FindStringSubmatchIndex(lexer.remainder())
	value := lexer.remainder()[match[6]:match[7]]
	lexer.advance(match[1])
	lexer.push(NewToken(ARGUMENT_BLOCK, strings.TrimSpace(value)))
}

func argumentElementHandler(lexer *lexer, regex *regexp.Regexp) {
	match := regex.FindStringSubmatchIndex(lexer.remainder())
	value := lexer.remainder()[match[6]:match[7]]
	lexer.advance(match[1])
	lexer.push(NewToken(ARGUMENT_ELEMENT, strings.TrimSpace(value)))
}
