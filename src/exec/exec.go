package exec

import (
	"exstream/cmd"
	"exstream/instruction"
	"fmt"
	"io"
	"os/exec"
)

type ExecCmd struct {
	cmd.Cmd
}

func (cmd *ExecCmd) Exec(event instruction.Event) instruction.Event {

	// TODO use args prefixed with delimiter to define delimiter
	// e.g. ;curl;-x PUT -abc "ölkjölkj"

	// TODO use input pipe to pass data to command
	// TODO implement command template
	// TODO implement input / execution context

	//for data := range instruction.Input {
	//	fmt.Printf("%s\n", data)
	//	instruction.Output <- data
	//}

	command := exec.Command("bash", "-c", "echo xxx")
	cmdIn, _ := command.StdinPipe()
	cmdOut, _ := command.StdoutPipe()
	err := command.Start()

	//_, err = cmdIn.Write([]byte("hello grep\ngoodbye grep"))
	if err != nil {
		fmt.Printf("ERROR: Instruction failed with %s", err)
	}
	err = cmdIn.Close()
	outputBytes, _ := io.ReadAll(cmdOut)
	err = command.Wait()

	fmt.Printf("INFO: command output %s\n", string(outputBytes))

	// potential splitting of output
	return event.Derive(outputBytes)
}

func cmd1() {
	// `*exec.Error` is returned if something goes wrong executing a command
	// `*exec.ExitError` is returned when the program itself exists w/ error, i.e. non-zero return
	cmdOut, err := exec.Command("date", "").Output()
	if err != nil {
		switch e := err.(type) {
		case *exec.Error:
			fmt.Println("failed executing:", err)
		case *exec.ExitError:
			fmt.Println("command exit rc =", e.ExitCode())
		default:
			panic(err)
		}
	}
	fmt.Printf("Output: %s", cmdOut)
}

func cmd3() {
	// Note that when spawning commands we need to
	// provide an explicitly delineated command and
	// argument array, vs. being able to just pass in one
	// command-line string. If you want to spawn a full
	// command with a string, you can use `bash`'s `-c`
	// option:
	instruction := exec.Command("bash", "-c", "ls -a -l -h")
	cmdOut, err := instruction.Output()
	if err != nil {
		panic(err)
	}
	fmt.Println("> ls -a -l -h")
	fmt.Println(string(cmdOut))
}
