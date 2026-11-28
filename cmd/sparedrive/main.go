package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"sparedrive/core"
)

func main() {
	dir := flag.String("dir", "./data", "data directory")
	lan := flag.String("lan", "127.0.0.1:9876", "LAN listener")
	public := flag.String("visitor", "127.0.0.1:9877", "public read-only listener")
	flag.Parse()
	drive, err := core.Start(core.Options{Directory: *dir, Password: os.Getenv("SPAREDRIVE_PASSWORD"), LANAddress: *lan, PublicAddress: *public})
	if err != nil {
		log.Fatal(err)
	}
	a, b := drive.Addresses()
	log.Printf("SpareDrive: LAN http://%s, visitor http://%s", a, b)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	<-sig
	drive.Stop()
}
