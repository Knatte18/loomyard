// machineusage.go reads the machine-wide usage records the account picks judge.

package claudeengine

import "fmt"

// accountUsage returns the machine-wide usage record of each account accounts holds, keyed by the account's id.
// An account with no record maps to the zero usageRecord.
func (c *Claude) accountUsage(accounts []numberedAccount) (map[string]usageRecord, error) {
	dir, err := c.machineDir()
	if err != nil {
		return nil, err
	}
	usage := make(map[string]usageRecord, len(accounts))
	for _, account := range accounts {
		id := account.id()
		record, err := readCacheRecord[usageRecord](usageFilePath(dir, id))
		if err != nil {
			return nil, fmt.Errorf("claudeengine: read the usage record of account %s: %w", id, err)
		}
		usage[id] = record
	}
	return usage, nil
}
