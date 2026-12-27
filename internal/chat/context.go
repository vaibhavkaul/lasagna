package chat

import "fmt"

// ContextUsage is live session state. A request can produce many readings,
// none of which should become permanent messages or split tool groups.
type ContextUsage struct {
	used, limit int64
}

func (c *ContextUsage) Update(used, limit int64) {
	if used > 0 && used <= limit && limit <= 1_000_000_000 {
		c.used, c.limit = used, limit
	}
}

func (c ContextUsage) Status() string {
	if c.limit == 0 {
		return ""
	}
	pct := c.used * 100 / c.limit
	if pct >= 80 {
		return fmt.Sprintf("Context · %d%% used (%d of %d tokens)", pct, c.used, c.limit)
	}
	return fmt.Sprintf("Context · %d%% used", pct)
}
