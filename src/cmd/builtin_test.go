package cmd

import (
	"bytes"
	"exstream/instruction"
	"testing"
)

func TestPrintCmd(t *testing.T) {
	inputEvent := instruction.NewEvent(instruction.NewContext(), []byte("test\n"))

	printCmd := &PrintCmd{}

	outputEvent := printCmd.Exec(inputEvent)

	if !bytes.Equal(inputEvent.Data, outputEvent.Data) {
		t.Fatalf(`Data mismatch: %s != %s`, inputEvent.Data, outputEvent.Data)
	}
}

func TestExecCmd(t *testing.T) {

	eventIn := instruction.NewEvent(instruction.NewContext(), []byte("test\n"))

	execCmd := &ExecCmd{}
	execCmd.Setup(instruction.NewArg("echo"))

	eventOut := execCmd.Exec(eventIn)

	if !bytes.Equal(eventIn.Data, eventOut.Data) {
		t.Fatalf(`Data mismatch: %s != %s`, eventIn.Data, eventOut.Data)
	}
}

func TestPrintExecCmd(t *testing.T) {
	inputEvent := instruction.NewEvent(instruction.NewContext(), []byte("test\n"))

	execCmd := &ExecCmd{}
	execCmd.Setup(instruction.NewArg("echo"))
	printCmd := &PrintCmd{}

	inputExec := make(chan instruction.Event)
	outputExecInputPrint := make(chan instruction.Event)
	outputPrint := make(chan instruction.Event)

	execCmd.Connect(inputExec, outputExecInputPrint)
	printCmd.Connect(outputExecInputPrint, outputPrint)

	go TriggerContinuous(execCmd.Cmd, execCmd)
	go TriggerContinuous(printCmd.Cmd, printCmd)
	inputExec <- inputEvent
	outputEvent := <-outputPrint

	close(inputExec)
	close(outputExecInputPrint)
	close(outputPrint)

	if !bytes.Equal(inputEvent.Data, outputEvent.Data) {
		t.Fatalf(`Data mismatch: %s != %s`, inputEvent.Data, outputEvent.Data)
	}
}

/*
func TestExecCmdX(t *testing.T) {
	dataIn := []byte("test\n")
	execCmd := ExecCmd{}

	input := make(<-chan *instruction.Event)
	output := make(chan<- *instruction.Event)

	printCmd := &PrintCmd{}
	printCmd.Connect(execCmd.Input, output)

	execCmd.Connect(printCmd.Output)

	arg := instruction.Arg{
		Ctx:  nil,
		Data: []string("echo "),
	}

	go execCmd.exec(&event)
	dataOut := <-output

	close(input)
	close(output)
	if bytes.Compare(dataIn, dataOut) != 0 {
		t.Fatalf(`Data mismatch: %s != %s`, dataIn, dataOut)
	}
}
*/
