// Fixture executable. The last 32 bytes hold the simulated version.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "version" {
		os.Exit(1)
	}
	f, err := os.Open(os.Args[0])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	f.Seek(-32, 2)
	b := make([]byte, 32)
	if _, err = f.Read(b); err != nil {
		panic(err)
	}
	fmt.Println(string(b))
}
