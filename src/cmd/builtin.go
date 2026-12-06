package cmd

import (
	"exstream/instruction"
	"fmt"
	"io"
	"os/exec"
)

func init() {
	// called automatically on module load/init
	// TODO XXX register all commands
	instruction.AddInstructionCreator("exec", MakeExecCmd)
	instruction.AddInstructionCreator("print", MakePrintCmd)
	instruction.AddInstructionCreator("echo", MakeEchoCmd)
}

type PrintCmd struct {
	Cmd
}

func MakePrintCmd() instruction.Instruction {
	return PrintCmd{
		NewCmd(),
	}
}

func (cmd *PrintCmd) Exec(event instruction.Event) instruction.Event {
	fmt.Printf("%s\n", event.Data)
	return event.Derive(event.Data)
}

type ExecCmd struct {
	Cmd
}

func MakeExecCmd() instruction.Instruction {
	return ExecCmd{
		NewCmd(),
	}
}

func (cmd *ExecCmd) Exec(event instruction.Event) instruction.Event {
	// TODO use command from args
	command := exec.Command("bash", "-c", cmd.Args[0].Arg+" "+string(event.Data))

	cmdIn, _ := command.StdinPipe()
	cmdOut, _ := command.StdoutPipe()
	err := command.Start()
	go func() {
		_, err = cmdIn.Write(event.Data)
	}()

	//_, err = cmdIn.Write(<-Input)
	if err != nil {

	}
	err = cmdIn.Close()

	grepBytes, _ := io.ReadAll(cmdOut)

	err = command.Wait()

	return event.Derive(grepBytes)
}

type EchoCmd struct {
	Cmd
}

func MakeEchoCmd() instruction.Instruction {
	return EchoCmd{
		NewCmd(),
	}
}

func (cmd *EchoCmd) Exec(event instruction.Event) instruction.Event {
	fmt.Printf("Print: %s\n", event.Data)
	return event.Derive(event.Data)
}
