package hosttriage

import (
	"reflect"
	"testing"
)

func TestParseFailedUnitsSkipsMaskedUnits(t *testing.T) {
	out := "openvpn@mandatory.service masked failed failed openvpn@mandatory.service\n" +
		"mcpshka-integration-admin-0123456789abcdef0123456789abcdef.service loaded failed failed /usr/local/libexec\n" +
		"zigbee2mqtt.service loaded failed failed Zigbee2MQTT\n\n"
	got := parseFailedUnits(out)
	want := []string{"mcpshka-integration-admin-0123456789abcdef0123456789abcdef.service", "zigbee2mqtt.service"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
