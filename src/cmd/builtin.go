package cmd

import (
	"exstream/instruction"
	"fmt"
	"io"
	"os/exec"
	"strings"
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
	return &PrintCmd{
		NewCmd(),
	}
}

func (instruction *PrintCmd) Exec(event instruction.Event) {
	for data := range instruction.Input {
		fmt.Printf("%s\n", data)
		instruction.Output <- data
	}
}

type ExecCmd struct {
	Cmd
}

func MakeExecCmd() instruction.Instruction {
	return &ExecCmd{
		NewCmd(),
	}
}

func (instruction *ExecCmd) Exec(event instruction.Event) {
	command := exec.Command("bash", "-c", strings.Join(event.Data[0][:], ""))

	cmdIn, _ := command.StdinPipe()
	cmdOut, _ := command.StdoutPipe()
	err := command.Start()
	go func() {
		_, err = cmdIn.Write(<-instruction.Input)
	}()

	//_, err = cmdIn.Write(<-Input)
	if err != nil {
		return
	}
	err = cmdIn.Close()

	grepBytes, _ := io.ReadAll(cmdOut)

	err = command.Wait()

	instruction.Output <- grepBytes
}

type EchoCmd struct {
	Cmd
}

func MakeEchoCmd() instruction.Instruction {
	return &EchoCmd{
		NewCmd(),
	}
}

func (cmd *EchoCmd) Exec(event *instruction.Event) {
	for data := range input {
		fmt.Printf("Print: %s\n", data)
		output <- data
	}
}
