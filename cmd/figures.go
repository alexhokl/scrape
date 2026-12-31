package cmd

import (
	"fmt"
	"os"

	"github.com/alexhokl/scrape/scraper"
	"github.com/spf13/cobra"
)

type figuresOptions struct {
	url    string
	file   string
	labels []string
}

var figuresOpts figuresOptions

// figuresCmd represents the figures command
var figuresCmd = &cobra.Command{
	Use:   "figures",
	Short: "print the figures of a fund page that follow given labels",
	Long: `Prints the text of a fund page that follows each label: the label and
the next 90 characters, once per distinct snippet, after dropping scripts,
styles and markup. Labels match without regard to case. Without --label, the
labels of an iShares fund page are used.`,
	Example: `  scrape figures -u https://www.ishares.com/us/products/239458/ishares-core-total-us-bond-market-etf
  scrape figures -f agg.html -l "Average Yield to Maturity" -l "Effective Duration"`,
	PersistentPreRunE: validateFiguresOptions,
	RunE:              printFigures,
}

func init() {
	rootCmd.AddCommand(figuresCmd)

	flags := figuresCmd.PersistentFlags()
	flags.StringVarP(&figuresOpts.url, "url", "u", "", "URL of the page to fetch")
	flags.StringVarP(&figuresOpts.file, "file", "f", "", "Path of a saved page")
	flags.StringArrayVarP(&figuresOpts.labels, "label", "l", nil, "Label of a figure (repeatable; default: iShares fund page labels)")
}

func validateFiguresOptions(_ *cobra.Command, _ []string) error {
	opts := &figuresOpts

	switch {
	case opts.url == "" && opts.file == "":
		return fmt.Errorf("one of url or file is required")
	case opts.url != "" && opts.file != "":
		return fmt.Errorf("only one of url or file is allowed")
	}

	return nil
}

func printFigures(_ *cobra.Command, _ []string) error {
	var body []byte
	var err error
	if figuresOpts.url != "" {
		body, err = scraper.FetchPage(figuresOpts.url)
		if err != nil {
			return fmt.Errorf("error fetching page: %w", err)
		}
	} else {
		body, err = os.ReadFile(figuresOpts.file)
		if err != nil {
			return fmt.Errorf("error reading page: %w", err)
		}
	}

	for _, line := range scraper.FindFigures(scraper.PageText(body), figuresOpts.labels) {
		if _, err := fmt.Fprintln(os.Stdout, line); err != nil {
			return fmt.Errorf("error writing output: %w", err)
		}
	}

	return nil
}
