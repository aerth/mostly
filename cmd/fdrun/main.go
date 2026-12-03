package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"

	"github.com/aerth/mostly/fds"
)

func r() int {
	return rand.Intn(fds.DefaultLimit) + 3
}

func main() {
	flag.Parse()
	files := fds.List()
	if len(files) <= 3 {
		fmt.Fprintf(os.Stderr, "This is a test program for ")
		fmt.Fprintf(os.Stderr, "\x1b]8;;%s\x07%s\x1b]8;;\x07\n",
			"https://github.com/aerth/mostly", "[🔗]mostly")
		fmt.Fprintf(os.Stderr, "\nExample usage:\n")
		fmt.Fprintf(os.Stderr, "\t%s %d<<<\"test\" %d>&2 %d>&2\n", os.Args[0], r(), r(), r())
		fmt.Fprintf(os.Stderr, "\t%s %d<<<\"test\" %d>&2 %d>&2\n", os.Args[0], r(), r(), r())
		fmt.Fprintf(os.Stderr, "\t%s %d<<<\"test\" %d>&2 %d>&2\n", os.Args[0], r(), r(), r())
		fmt.Fprintf(os.Stderr, "\t%s %d<<<\"test\" %d>&2 %d>&2\n", os.Args[0], r(), r(), r())
		fmt.Fprintf(os.Stderr, "\t%s %d<<<\"test\" %d>&2 %d>&2\n", os.Args[0], r(), r(), r())
		os.Exit(1)
	}
	defer func() {
		if err := fds.CloseAll(); err != nil {
			println(err.Error())
		}
	}()
	for i := range files {
		fmt.Printf("fd-%d read=%v write=%v\n", files[i],
			fds.Readable(files[i]),
			fds.Writable(files[i]))
	}
}
