package instruction

import "fmt"

var instructions = map[string]interface{}{}

func AddInstructionCreator(name string, creator func() Instruction) {
	instructions[name] = creator
}

func CreateInstruction(name string) Instruction {
	creator := instructions[name]
	if creator == nil {
		panic(fmt.Sprintf("Unknown instruction: %s", name))
	}
	return creator.(func() Instruction)()
}

type Executable interface {
	Exec(event Event)
}

type Connectable interface {
	ConnectInput(input <-chan Event)
	ConnectOutput(output chan<- []Event)
}

type Instruction interface {
	Executable
	Connectable
}

type Arg struct {
	arg string
}

func NewArg(arg string) *Arg {
	return &Arg{arg}
}

type Context map[string]interface{}

func NewContext() *Context {
	return &Context{}
}

type Event struct {
	Ctx  Context
	Data []string
}

func NewEvent(ctx Context, data []string) *Event {
	return &Event{ctx, data}
}
