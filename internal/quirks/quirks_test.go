package quirks

import "testing"

func TestIsStalwart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		daemonName string
		want       bool
	}{
		{"Stalwart v1.0.3", true},
		{"Stalwart v0.15.0", true},
		{"", false},
		{"Stalwart", false},
		{"stalwart v1.0.3", false},
		{"smtpd", false},
		{"MTA Stalwart v1.0.3", false},
	}
	for _, tt := range tests {
		if got := IsStalwart(tt.daemonName); got != tt.want {
			t.Errorf("IsStalwart(%q) = %v, want %v", tt.daemonName, got, tt.want)
		}
	}
}

func TestIsSendmail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mtaVersion string
		want       bool
	}{
		{"8.15.2", true},
		{"8.15.2-ubuntu12", true},
		{"Postfix 8.15.2", false},
	}
	for _, tt := range tests {
		if got := IsSendmail(tt.mtaVersion); got != tt.want {
			t.Errorf("IsSendmail(%q) = %v, want %v", tt.mtaVersion, got, tt.want)
		}
	}
}

func TestIsStalwartBefore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		daemonName string
		want       bool
	}{
		{"Stalwart v1.0.3", true},
		{"Stalwart v0.16.27", true},
		{"Stalwart v1.0.99", true},
		{"Stalwart v1.1.0", false},
		{"Stalwart v1.1.0-rc1", false},
		{"Stalwart v1.2.2", false},
		{"Stalwart v2.0.0", false},
		{"Stalwart v10.0.0", false},
		// unparsable versions count as old
		{"Stalwart v", true},
		{"Stalwart vnext", true},
		{"Stalwart v99999999999999999999.0.0", true},
		// not Stalwart
		{"", false},
		{"smtpd", false},
	}
	for _, tt := range tests {
		if got := IsStalwartBefore(tt.daemonName, 1, 1, 0); got != tt.want {
			t.Errorf("IsStalwartBefore(%q, 1, 1, 0) = %v, want %v", tt.daemonName, got, tt.want)
		}
	}
	if !StalwartLegacyHeaders("Stalwart v1.0.3") || StalwartLegacyHeaders("Stalwart v1.1.0") {
		t.Error("StalwartLegacyHeaders() is wrong")
	}
	if !StalwartSkipsEOBWithNoBody("Stalwart v1.1.0") || StalwartSkipsEOBWithNoBody("Stalwart v1.1.1") {
		t.Error("StalwartSkipsEOBWithNoBody() is wrong")
	}
}
