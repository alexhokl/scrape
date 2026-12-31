package cmd

import (
	"fmt"
	"os"
	"regexp"

	"github.com/alexhokl/scrape/scraper"
	"github.com/spf13/cobra"
)

type announcementsOptions struct {
	source   string
	code     string
	fromDate string
	toDate   string
	title    string
}

var announcementsOpts announcementsOptions

// announcementsBaseURL is where HKEXnews requests go; tests point it at a
// local server.
var announcementsBaseURL = scraper.HKEXBaseURL

var yyyymmddPattern = regexp.MustCompile(`^[0-9]{8}$`)

// announcementsCmd represents the announcements command
var announcementsCmd = &cobra.Command{
	Use:               "announcements",
	Short:             "list announcements of a listed company",
	Long:              "List announcements of a Hong Kong stock between two dates, one line per announcement: date, title and address of the PDF. Title words match regardless of case and order.",
	PersistentPreRunE: validateAnnouncementsOptions,
	RunE:              listAnnouncements,
}

func init() {
	rootCmd.AddCommand(announcementsCmd)

	flags := announcementsCmd.PersistentFlags()
	flags.StringVar(&announcementsOpts.source, "source", "", "Source type (hkex)")
	flags.StringVar(&announcementsOpts.code, "code", "", "Stock code, with or without leading zeros (e.g. 00823)")
	flags.StringVar(&announcementsOpts.fromDate, "from", "", "First date (yyyymmdd)")
	flags.StringVar(&announcementsOpts.toDate, "to", "", "Last date (yyyymmdd)")
	flags.StringVar(&announcementsOpts.title, "title", "", "Words the title must contain, in any order and case")

	cobra.CheckErr(announcementsCmd.MarkPersistentFlagRequired("source"))
	cobra.CheckErr(announcementsCmd.MarkPersistentFlagRequired("code"))
	cobra.CheckErr(announcementsCmd.MarkPersistentFlagRequired("from"))
	cobra.CheckErr(announcementsCmd.MarkPersistentFlagRequired("to"))
}

func validateAnnouncementsOptions(_ *cobra.Command, _ []string) error {
	opts := &announcementsOpts

	switch opts.source {
	case "hkex":
		break

	default:
		return fmt.Errorf("invalid source: %s", opts.source)
	}

	if opts.code == "" {
		return fmt.Errorf("code is required")
	}
	if !yyyymmddPattern.MatchString(opts.fromDate) {
		return fmt.Errorf("invalid from date (expected yyyymmdd): %s", opts.fromDate)
	}
	if !yyyymmddPattern.MatchString(opts.toDate) {
		return fmt.Errorf("invalid to date (expected yyyymmdd): %s", opts.toDate)
	}

	return nil
}

func listAnnouncements(_ *cobra.Command, _ []string) error {
	opts := &announcementsOpts
	hkex := &scraper.HKEXScraper{BaseURL: announcementsBaseURL}
	announcements, err := hkex.Announcements(opts.code, opts.fromDate, opts.toDate)
	if err != nil {
		return fmt.Errorf("error listing announcements: %w", err)
	}

	matches := scraper.FilterAnnouncementsByTitle(announcements, opts.title)
	for _, a := range matches {
		if _, err := fmt.Fprintf(os.Stdout, "%s %s %s\n", a.Date, a.Title, a.URL); err != nil {
			return fmt.Errorf("error writing output: %w", err)
		}
	}
	if len(matches) == 0 {
		if _, err := fmt.Fprintf(os.Stderr, "No match among %d announcements.\n", len(announcements)); err != nil {
			return fmt.Errorf("error writing output: %w", err)
		}
	}

	return nil
}
