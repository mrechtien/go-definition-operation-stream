package parser

import (
	"exstream/instruction"
	"exstream/lexer"
	"log"
)

func Parse(tokens []lexer.Token) {

	instructions := make([]instruction.Instruction, 0)
	var inst instruction.Instruction

	for _, token := range tokens {

		indent := 0

		switch token.Kind {
		case lexer.INDENTATION:
			indent++
		case lexer.INSTRUCTION:
			inst = instruction.CreateInstruction(token.Value)
			instructions = append(instructions, inst)
			indent = 0
		case lexer.ARGUMENT:

			indent = 0
		case lexer.ARGUMENT_BLOCK:

			indent = 0
		case lexer.ARGUMENT_ELEMENT:

			indent = 0
		case lexer.COMMENT:

			indent = 0
		default:
			log.Fatalln("Invalid mapping name in config: ", token.Value)
		}
	}

}
