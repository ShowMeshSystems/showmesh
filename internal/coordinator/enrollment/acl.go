package enrollment

import (
	"bytes"
	"fmt"

	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// reservedBrokerUsernames are the fixed broker roles no node may use, the
// list deploy/mosquitto/generate-credentials.sh's is_fixed_role holds.
var reservedBrokerUsernames = map[string]bool{
	"coordinator": true, "fpp": true, "healthcheck": true, "observer": true, "integration": true,
}

// IsReservedNodeID reports whether nodeID names a fixed broker role.
func IsReservedNodeID(nodeID string) bool { return reservedBrokerUsernames[nodeID] }

const integrationUsername = "integration"

// hasIntegrationNodeBlock reports whether a generated access list grants a
// node named integration its topics.
func hasIntegrationNodeBlock(acl []byte) bool {
	return bytes.Contains(acl, []byte("\n# Provisioned ShowMesh agent: "+integrationUsername+"\n"))
}

// renderACL builds acl.generated.conf from acl.conf and the password file
// by the rules of render_acl in deploy/mosquitto/generate-credentials.sh,
// byte for byte. keepIntegrationNode keeps the agent block of a node enrolled
// as integration before that name was reserved.
func renderACL(base, passwd []byte, keepIntegrationNode bool) ([]byte, error) {
	var out bytes.Buffer
	out.Write(base)
	for _, username := range passwdUsernames(passwd) {
		keep := username == integrationUsername && keepIntegrationNode
		if username == "" || (reservedBrokerUsernames[username] && !keep) {
			continue
		}
		if mqttproto.ValidateNodeID(username) != nil {
			return nil, unavailable("The broker password file has a login named %q, which is not a valid node ID. Remove or rename that line.", username)
		}
		fmt.Fprintf(&out, `
# Provisioned ShowMesh agent: %[1]s
user %[1]s
topic write showmesh/nodes/%[1]s/hello
topic write showmesh/nodes/%[1]s/lwt
topic write showmesh/nodes/%[1]s/observed/#
topic write showmesh/nodes/%[1]s/result/+
topic read  showmesh/nodes/%[1]s/cmd
topic read  showmesh/events/show_mode
topic read  showmesh/events/weather_delay
`, username)
	}
	return out.Bytes(), nil
}
