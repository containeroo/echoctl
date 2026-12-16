package execution

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/containeroo/echo/pkg/protocol"
)

func TestTailBuffer(t *testing.T) {
	t.Parallel()

	t.Run("retains only the latest bytes across writes", func(t *testing.T) {
		t.Parallel()

		buffer := tailBuffer{limit: 5}

		_, err := buffer.Write([]byte("1234"))
		require.NoError(t, err)

		_, err = buffer.Write([]byte("5678"))
		require.NoError(t, err)

		assert.Equal(t, "45678", buffer.message())
	})

	t.Run("large writes stay bounded and remove invalid text", func(t *testing.T) {
		t.Parallel()

		buffer := tailBuffer{limit: protocol.MaxMessageBytes}
		input := strings.Repeat("x", 10000) + "\xff\x00\x1b\né"

		n, err := buffer.Write([]byte(input))
		require.NoError(t, err)

		assert.Equal(t, len(input), n)
		assert.Len(t, buffer.data, protocol.MaxMessageBytes)
		assert.True(t, strings.HasSuffix(buffer.message(), "\né"))
		require.NoError(t, protocol.ValidateMessage(buffer.message()))
	})
}
