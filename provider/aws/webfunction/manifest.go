package webfunction

type manifestEntry struct {
	Name        string        `json:"name"`
	Type        string        `json:"type"`
	Entry       string        `json:"entry"`
	WebFunction manifestBuild `json:"webFunction"`
}

type manifestBuild struct {
	Format      string   `json:"format"`
	PortPrelude bool     `json:"portPrelude"`
	SourceMaps  bool     `json:"sourceMaps"`
	BootCheck   bool     `json:"bootCheck"`
	Files       []string `json:"files,omitempty"`
}

func manifestEntryFor(name string, args WebFunctionArgs) manifestEntry {
	format := args.Format
	if format == "" {
		format = "esm"
	}
	return manifestEntry{
		Name:  name,
		Type:  typeToken,
		Entry: args.Entry,
		WebFunction: manifestBuild{
			Format:      format,
			PortPrelude: boolOr(args.PortPrelude, true),
			SourceMaps:  boolOr(args.SourceMaps, true),
			BootCheck:   boolOr(args.BootCheck, true),
			Files:       args.Files,
		},
	}
}
