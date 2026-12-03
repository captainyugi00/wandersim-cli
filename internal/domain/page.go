package domain

// PageFrame is one browser action as the live page view shows it.
type PageFrame struct {
	Agent  AgentID
	Tab    TabID
	URL    string
	Title  string
	Action string
	// Shot is a PNG of the page after the action, or nil when none was
	// taken.
	Shot []byte
}
