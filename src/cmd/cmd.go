package cmd

import (
	"exstream/instruction"
)

type Cmd struct {
	Input  <-chan instruction.Event
	Output chan<- instruction.Event
	Args   []instruction.Arg
}

func (cmd *Cmd) Setup(args ...instruction.Arg) {
	cmd.Args = args
}

func (cmd *Cmd) Connect(input <-chan instruction.Event, output chan<- instruction.Event) {
	cmd.Input = input
	cmd.Output = output
}

func TriggerOnce(cmd Cmd, executable instruction.Executable) {
	event := <-cmd.Input
	cmd.Output <- executable.Exec(event)
}

func TriggerContinuous(cmd Cmd, executable instruction.Executable) {
	for event := range cmd.Input {
		cmd.Output <- executable.Exec(event)
	}
}

func NewCmd() Cmd {
	return Cmd{}
}

func xxx() {
	c := &Cmd{
		Input:  make(<-chan instruction.Event),
		Output: make(chan<- instruction.Event),
		Args:   make([]instruction.Arg, 0),
	}
	c.Connect(nil, nil)
	c.Setup()
	//c.Exec(Nil)
}
