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
	return creator.(func() *Instruction)()
}

type Executable interface {
	Setup(args ...Arg)
	Exec(event Event) Event
	Connect(input <-chan Event, output chan<- Event)
}

type Instruction interface {
}

type Arg struct {
	Arg string
}

func NewArg(arg string) Arg {
	return Arg{arg}
}

// context needs to be derivable allowing evolution when

type Context map[string]interface{}

func NewContext() Context {
	return Context{}
}

type Event struct {
	Context Context
	Data    []byte
}

func NewEvent(context Context, data []byte) Event {
	return Event{context, data}
}

func (event *Event) Derive(data []byte) Event {
	return NewEvent(event.Context, data)
}
