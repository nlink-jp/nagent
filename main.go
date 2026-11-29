package main

import "github.com/nlink-jp/nagent/cmd"

var version = "dev"

func main() {
	cmd.Execute(version)
}
