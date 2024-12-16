package cmd

import "exstream/instruction"

type Cmd struct {
	instruction.Instruction
	Input  <-chan []byte
	Output chan<- []byte
	Args   []instruction.Arg
}

func (cmd *Cmd) Exec(event *instruction.Event) {

	// TODO XXX

}

func (cmd *Cmd) ConnectInput(input <-chan []byte) {
	cmd.Input = input
}

func (cmd *Cmd) ConnectOutput(output chan<- []byte) {
	cmd.Output = output
}

func NewCmd() Cmd {
	return Cmd{}
}

func XXX() {
	var c instruction.Instruction
	c = &Cmd{
		Input:  make(<-chan []byte),
		Output: make(chan<- []byte),
	}
	c.Exec(instruction.NewEvent(nil, nil))
}
