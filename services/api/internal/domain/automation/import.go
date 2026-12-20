package automationdom

// ImportAutomation is one Automation graph inserted by a configuration-bundle
// import. The caller supplies fresh UUIDs for the Automation, its Nodes and
// its Edges; the repository writes all of them inside the bundle transaction.
type ImportAutomation struct {
	Automation *Automation
	Nodes      []*Node
	Edges      []*Edge
}
