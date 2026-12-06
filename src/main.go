package main

import (
	_ "exstream/cmd"
	"exstream/lexer"
	"exstream/parser"
	"fmt"
	"os"
)

func run() {
	fileName := "examples/lang_01.ist"

	bytes, err := os.ReadFile(fileName)
	if err != nil {
		panic(fmt.Sprintf("Could not read file: %s", fileName))
	}

	source := string(bytes)
	tokens := lexer.Tokenize(source)

	for _, token := range tokens {
		token.Debug()
	}

	parser.Parse(tokens)

}

func mainXX() {

	run()

}
