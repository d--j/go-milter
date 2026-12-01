// Package integration has integration tests and utilities for integration tests.
package integration

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/d--j/go-milter"

	"github.com/d--j/go-milter/mailfilter"
	"golang.org/x/tools/go/buildutil"
)

var Network = flag.String("network", "", "network")
var Address = flag.String("address", "", "address")
var ExpectedBackends = flag.Uint("expected-backends", 0, "number of expected backends")
var Tags []string

const ExitSkip = 99

func init() {
	flag.Var((*buildutil.TagsFlag)(&Tags), "tags", buildutil.TagsFlagDoc)
}

func Test(decider mailfilter.DecisionModificationFunc, opts ...mailfilter.Option) {
	if !flag.Parsed() {
		flag.Parse()
	}
	if Network == nil || *Network == "" {
		log.Fatal("no network specified")
	}
	if Address == nil || *Address == "" {
		log.Fatal("no address specified")
	}
	filter, err := mailfilter.New(*Network, *Address, decider, opts...)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Started milter on %s:%s", filter.Addr().Network(), filter.Addr().String())

	// wait for SIGINT or SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	stop() // a second signal kills the program immediately

	log.Printf("Gracefully shutting down milter…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := filter.Shutdown(shutdownCtx); err != nil {
		log.Println(err)
	}

	filter.Wait()

	if filter.MilterCount() != uint64(*ExpectedBackends) {
		log.Printf("expected %d backends, got %d", *ExpectedBackends, filter.MilterCount())
	}
}

func TestServer(opts ...milter.Option) {
	if !flag.Parsed() {
		flag.Parse()
	}
	if Network == nil || *Network == "" {
		log.Fatal("no network specified")
	}
	if Address == nil || *Address == "" {
		log.Fatal("no address specified")
	}
	if len(opts) == 0 {
		log.Fatal("no options specified")
	}
	// create socket to listen on
	socket, err := net.Listen(*Network, *Address)
	if err != nil {
		log.Fatal(err)
	}
	defer socket.Close()

	server := milter.NewServer(opts...)

	// stop on SIGINT or SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// start the milter
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := server.Serve(socket); err != nil && !errors.Is(err, milter.ErrServerClosed) {
			log.Println(err)
		}
		stop() // also end main when Serve fails
	})

	log.Printf("Started milter on %s:%s", socket.Addr().Network(), socket.Addr().String())

	<-ctx.Done()
	stop() // a second signal kills the program immediately

	log.Printf("Gracefully shutting down milter…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Println(err)
	}
	wg.Wait()

	if server.MilterCount() != uint64(*ExpectedBackends) {
		log.Printf("expected %d backends, got %d", *ExpectedBackends, server.MilterCount())
	}
}

func HasTag(tag string) bool {
	if !flag.Parsed() {
		flag.Parse()
	}
	return slices.Contains(Tags, tag)
}

func Skip(reason string) {
	log.Printf("skip test: %s", reason)
	os.Exit(ExitSkip)
}

func RequiredTags(tags ...string) {
	for _, t := range tags {
		if !HasTag(t) {
			Skip(fmt.Sprintf("required tags not met: %s", strings.Join(tags, ",")))
		}
	}
}
