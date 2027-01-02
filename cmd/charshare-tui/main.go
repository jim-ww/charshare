// Command charshare-tui is Charshare for the terminal.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/gdamore/tcell/v3"
	"github.com/mattn/go-sixel"

	"charshare/core/network"
	"charshare/native"
	"charshare/tui"
	"charshare/tui/ui"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [link to a chat or character]\n", os.Args[0])
		flag.PrintDefaults()
	}
	noSixel := flag.Bool("no-sixel", false, "draw images with characters only")
	flag.Parse()
	if err := run(flag.Arg(0), !*noSixel); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(link string, images bool) error {
	log.SetOutput(io.Discard) // it would end up on the screen
	var width, height int
	if images && sixel.IsSupported() { // asks the terminal, so before tcell uses it
		if w, h, err := sixel.CellSize(); err == nil {
			width, height = w, h
		}
	}
	tty, err := tcell.NewDevTty()
	if err != nil {
		return err
	}
	screen, err := tcell.NewTerminfoScreenFromTty(ui.NewTty(tty))
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
	screen.EnablePaste()

	platform := native.Platform(network.NewPolicy(network.Settings{Mode: network.Offline}))
	defer platform.Engine.Stop()
	app := tui.New(screen, platform, tui.Keychain{
		Save: native.SavePassphrase, Saved: native.SavedPassphrase, Forget: native.ForgetPassphrase,
		Off: native.KeychainOff, Use: native.UseKeychain,
	})
	app.SixelCell.W, app.SixelCell.H = width, height

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-stop
		app.Do(app.Quit)
	}()
	return app.Run(link)
}
