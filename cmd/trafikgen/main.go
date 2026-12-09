// This is a helper CLI to download all the schemas from Trafikverket,
// uncompress them and then generate the code. Only people developing on
// trafikinfo itself should ever have a need for it, as the resulting code
// is included in the package.
//
// To update the generated code, run from the module root:
//
//	go run ./cmd/trafikgen
//
// or, equivalently, go generate. The download and generate subcommands run
// the two halves separately, which is handy when debugging the generator.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
)

var (
	regenCmd     = newCmd("regen", "This command downloads the schemas, generates the code and replaces the generated packages in the module. It is the default when no subcommand is given.")
	generatorCmd = newCmd("generate", "This command generates the Go code for each schema definition file.")
	downloadCmd  = newCmd("download", "This command downloads all known schemas from Trafikverket and unpacks them in the output directory. This directory can be passed as the '-schema-dir' to the generate command.")

	subnames = []string{
		regenCmd.Name(),
		generatorCmd.Name(),
		downloadCmd.Name(),
	}

	schemaDir   = generatorCmd.String("schema-dir", "", "path to directory with all the schemas")
	outputDir   = generatorCmd.String("output-dir", "", "path to the package root to output the Go code in")
	downloadDir = downloadCmd.String("download-dir", "", "path to directory to download the schemas to")
	rootDir     = regenCmd.String("root", ".", "path to the trafikinfo module root")
	reportFile  = regenCmd.String("report", "", "if set, write the public API the regeneration removed to this file, one per line")
	summaryFile = regenCmd.String("summary", "", "if set, write a Markdown summary of the changes to this file")
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		args = []string{regenCmd.Name()}
	}
	switch args[0] {
	case "regen":
		regenCmd.Parse(args[1:])
		if err := regen(ctx, *rootDir, *reportFile, *summaryFile); err != nil {
			cancel()
			fatal(err)
		}
	case "generate":
		generatorCmd.Parse(args[1:])
		if *schemaDir == "" {
			log.Fatal("schema-dir must be set")
		}
		if *outputDir == "" {
			log.Fatal("output-dir must be set")
		}
		if err := generate(ctx, *schemaDir, *outputDir); err != nil {
			log.Fatal(err)
		}
	case "download":
		downloadCmd.Parse(args[1:])
		if *downloadDir == "" {
			log.Fatalf("download-dir must be set")
		}
		tmpdir, err := os.MkdirTemp("", "trafikgen-*")
		if err != nil {
			log.Fatal(err)
		}
		err = func() error {
			defer os.RemoveAll(tmpdir)
			log.Println("schema download starting...")
			if err := download(ctx, tmpdir); err != nil {
				return fmt.Errorf("schema download failed:\n%w", err)
			}
			log.Println("schema download completed")
			if err := extract(ctx, tmpdir, *downloadDir); err != nil {
				return fmt.Errorf("schema extraction failed: %w", err)
			}
			log.Println("schema extraction completed")
			return nil
		}()
		if err != nil {
			cancel()
			fatal(err)
		}
	default:
		log.Fatalf("[ERROR] unknown subcommand '%s', available subcommands are: %s", args[0], strings.Join(subnames, ", "))
	}
}

// exitDownload is the exit code when fetching from Trafikverket failed,
// which is worth retrying later. Any other failure exits with 1.
const exitDownload = 3

func fatal(err error) {
	log.Print(err)
	var dl *downloadError
	if errors.As(err, &dl) {
		os.Exit(exitDownload)
	}
	os.Exit(1)
}

func newCmd(name, descr string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprintf(f.Output(), "Usage of: %s\n\n", fmt.Sprintf("%s %s", os.Args[0], name))
		fmt.Fprintf(f.Output(), "%s", descr+"\n")
		f.PrintDefaults()
	}

	return f
}
