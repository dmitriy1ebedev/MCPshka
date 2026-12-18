package adminsession

import "testing"

func TestValidPurpose(t *testing.T) {
	if !ValidPurpose("Проверка проекта") || ValidPurpose("second\nline") {
		t.Fatal("invalid Face ID purpose validation")
	}
}
