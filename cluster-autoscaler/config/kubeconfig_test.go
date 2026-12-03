/*
Copyright The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package config

import (
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestKubeconfigAuthenticationValidation(t *testing.T) {
	missingFile := filepath.Join(t.TempDir(), "missing-credential")

	tests := []struct {
		name        string
		authInfo    clientcmdapi.AuthInfo
		errContains string
	}{
		{
			name:     "empty authinfo",
			authInfo: clientcmdapi.AuthInfo{},
		},
		{
			name:     "inline token",
			authInfo: clientcmdapi.AuthInfo{Token: "dummy-inline-token"},
		},
		{
			name:     "basic credentials",
			authInfo: clientcmdapi.AuthInfo{Username: "test-user", Password: "dummy-password"},
		},
		{
			name:     "token file",
			authInfo: clientcmdapi.AuthInfo{TokenFile: missingFile},
		},
		{
			name:     "token file with inline token",
			authInfo: clientcmdapi.AuthInfo{Token: "dummy-inline-token", TokenFile: missingFile},
		},
		{
			name: "exec",
			authInfo: clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
				Command:         missingFile,
				APIVersion:      "client.authentication.k8s.io/v1",
				InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
			}},
			errContains: "exec credential plugin is not supported",
		},
		{
			name:        "certificate file",
			authInfo:    clientcmdapi.AuthInfo{ClientCertificate: missingFile},
			errContains: "clientCertificate file is not supported",
		},
		{
			name:        "key file",
			authInfo:    clientcmdapi.AuthInfo{ClientKey: missingFile},
			errContains: "clientKey file is not supported",
		},
		{
			name:        "impersonation",
			authInfo:    clientcmdapi.AuthInfo{Impersonate: "another-user"},
			errContains: "impersonation is not supported",
		},
		{
			name: "auth provider",
			authInfo: clientcmdapi.AuthInfo{AuthProvider: &clientcmdapi.AuthProviderConfig{
				Name:   "oidc",
				Config: map[string]string{"client-id": "test"},
			}},
			errContains: "auth-provider is not supported",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			config := clientcmdapi.Config{
				AuthInfos: map[string]*clientcmdapi.AuthInfo{
					"test-user": &tc.authInfo,
				},
			}
			err := validateConfig(config)
			if tc.errContains != "" {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring(tc.errContains))
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}
