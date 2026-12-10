package rootbroker

import (
	"time"

	"mcpshka/internal/brokerintegration"
)

var integrationBroker = brokerintegration.Broker{
	Helper:          executorHelper,
	SocketPath:      DefaultSocketPath,
	ValidHex:        validHex,
	SafeOwner:       safeOwner,
	ValidRepository: recipeRepository.MatchString,
	ValidateHelper:  validateRootOwnedExecutable,
	AuthorizeAdmin: func(args []string) error {
		lock, _, err := adminLegacyLeaseSession(args, time.Now())
		if err != nil {
			return err
		}
		lock.Close()
		return nil
	},
	NewOutput: func(limit int) brokerintegration.Output {
		return &limitedBuffer{limit: limit}
	},
}

func (b *limitedBuffer) Truncated() bool { return b.truncated }

func RunIntegrationAdminWorker(args []string) ([]byte, error) {
	return integrationBroker.RunWorker(args, runExecutor)
}
