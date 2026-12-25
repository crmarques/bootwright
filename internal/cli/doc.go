/*
Package cli is the command line. It asks, shows and gives exit codes. What a command does is in the packages below it.

  - commands.go is the table of all commands. A new command is a row there and a function that gets a session.
  - parse.go is the grammar, help.go the help.
  - cli.go runs one command. It becomes root, opens the context and locks it when the row says so. Then it ends the
    command: output, errors, exit code.
  - output.go writes text and JSON. A table (type rows) is both. consent.go asks, root.go becomes root, open.go loads the
    input, work.go connects the package build, display.go shows running units.

Every other file holds the commands of one row of the help.
*/
package cli
