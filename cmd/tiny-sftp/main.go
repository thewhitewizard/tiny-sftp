package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/thewhitewizard/tiny-sftp/internal/config"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	configPath := flag.String("config", "", "path to the JSON configuration file")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if _, err := config.Load(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("configuration OK")
}
