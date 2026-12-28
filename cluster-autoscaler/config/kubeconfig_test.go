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
	"testing"

	. "github.com/onsi/gomega"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestKubeconfigAuthenticationValidation(t *testing.T) {
	const validTokenFile = "/var/run/secrets/gardener.cloud/generic-kubeconfig/token"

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
			name: "invalid token file",
			authInfo: clientcmdapi.AuthInfo{
				TokenFile: "/var/run/secrets/kubernetes.io/serviceaccount/token",
			},
			errContains: "projected SA token cannot be requested",
		},
		{
			name: "invalid token file with multiple / in path",
			authInfo: clientcmdapi.AuthInfo{
				TokenFile: "/var/run/secrets/kubernetes.io/serviceaccount//token",
			},
			errContains: "projected SA token cannot be requested",
		},
		{
			name: "invalid token file with . in path",
			authInfo: clientcmdapi.AuthInfo{
				TokenFile: "/var/run/secrets/kubernetes.io/serviceaccount/./token",
			},
			errContains: "projected SA token cannot be requested",
		},
		{
			name:     "vaild token file",
			authInfo: clientcmdapi.AuthInfo{TokenFile: validTokenFile},
		},
		{
			name:     "token file with inline token",
			authInfo: clientcmdapi.AuthInfo{Token: "dummy-inline-token", TokenFile: validTokenFile},
		},
		{
			name: "exec",
			authInfo: clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
				Command:         "dummy-command",
				APIVersion:      "client.authentication.k8s.io/v1",
				InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
			}},
			errContains: "exec credential plugin is not supported",
		},
		{
			name:        "certificate file",
			authInfo:    clientcmdapi.AuthInfo{ClientCertificate: "dummy-cert"},
			errContains: "clientCertificate file is not supported",
		},
		{
			name:        "key file",
			authInfo:    clientcmdapi.AuthInfo{ClientKey: "dummy-client-key"},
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
		{
			name: "authprovider with empty data",
			authInfo: clientcmdapi.AuthInfo{AuthProvider: &clientcmdapi.AuthProviderConfig{
				Name:   "",
				Config: map[string]string{},
			}},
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
