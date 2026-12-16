//go:build windows

package main

import "testing"

func TestMAPIClientRegistered(t *testing.T) {
	type key struct {
		hkcu   bool
		subkey string
		name   string
	}
	tests := []struct {
		name string
		reg  map[key]string
		want bool
	}{
		{
			name: "no default client",
			reg:  map[key]string{},
			want: false,
		},
		{
			name: "hklm default with DLLPath",
			reg: map[key]string{
				{false, `SOFTWARE\Clients\Mail`, ""}:                            "Mozilla Thunderbird",
				{false, `SOFTWARE\Clients\Mail\Mozilla Thunderbird`, "DLLPath"}: `C:\Program Files\Mozilla Thunderbird\mozMapi32_InUse.dll`,
			},
			want: true,
		},
		{
			name: "hkcu overrides hklm with DLLPathEx",
			reg: map[key]string{
				{true, `SOFTWARE\Clients\Mail`, ""}:                     "CustomMail",
				{false, `SOFTWARE\Clients\Mail`, ""}:                    "MissingMail",
				{true, `SOFTWARE\Clients\Mail\CustomMail`, "DLLPathEx"}: `C:\Mail\mapi.dll`,
			},
			want: true,
		},
		{
			name: "hklm default with MSIComponentID",
			reg: map[key]string{
				{false, `SOFTWARE\Clients\Mail`, ""}:                                 "Microsoft Outlook",
				{false, `SOFTWARE\Clients\Mail\Microsoft Outlook`, "MSIComponentID"}: "{FF1D0740-D227-11D1-A4B0-006008AF820E}",
			},
			want: true,
		},
		{
			name: "default client without provider value",
			reg: map[key]string{
				{false, `SOFTWARE\Clients\Mail`, ""}: "MailStub",
			},
			want: false,
		},
		{
			name: "whitespace-only values",
			reg: map[key]string{
				{false, `SOFTWARE\Clients\Mail`, ""}:            "   ",
				{false, `SOFTWARE\Clients\Mail\   `, "DLLPath"}: `C:\mapi.dll`,
			},
			want: false,
		},
		{
			name: "whitespace-only DLLPath",
			reg: map[key]string{
				{false, `SOFTWARE\Clients\Mail`, ""}:                 "StubMail",
				{false, `SOFTWARE\Clients\Mail\StubMail`, "DLLPath"}: "   ",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := hasMAPIProvider(func(hkcu bool, subkey, name string) (string, bool) {
				v, ok := tc.reg[key{hkcu, subkey, name}]
				return v, ok
			})
			if got != tc.want {
				t.Fatalf("hasMAPIProvider() = %v, want %v", got, tc.want)
			}
		})
	}
}
