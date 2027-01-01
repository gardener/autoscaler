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
	"fmt"
	"path/filepath"
	"strings"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// RESTConfigFromKubeconfigFile validates a kubeconfig file before constructing a REST config.
func RESTConfigFromKubeconfigFile(kubeconfigFile string) (*rest.Config, error) {
	return restConfigFromClientConfig(clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfigFile},
		&clientcmd.ConfigOverrides{ClusterInfo: clientcmdapi.Cluster{Server: ""}},
	))
}

func restConfigFromClientConfig(clientConfig clientcmd.ClientConfig) (*rest.Config, error) {
	rawConfig, err := clientConfig.RawConfig()
	if err != nil {
		return nil, err
	}

	if err := validateConfig(rawConfig); err != nil {
		return nil, err
	}

	return clientConfig.ClientConfig()
}

// validateConfig rejects kubeconfigs whose auth info uses credential forms that could
// exfiltrate the controller's own token. Only inline token, tokenFile (not requesting
// serviceaccount token), client-cert-data and client-key-data are allowed.
func validateConfig(config clientcmdapi.Config) error {
	const serviceAccountTokenString = "serviceaccount/token"

	for user, authInfo := range config.AuthInfos {
		switch {
		case authInfo.Exec != nil:
			return fmt.Errorf("user %q: exec credential plugin is not supported", user)
		case authInfo.ClientCertificate != "":
			return fmt.Errorf("user %q: clientCertificate file is not supported (use clientCertificateData)", user)
		case authInfo.ClientKey != "":
			return fmt.Errorf("user %q: clientKey file is not supported (use clientKeyData)", user)
		case authInfo.AuthProvider != nil && len(authInfo.AuthProvider.Config) > 0:
			return fmt.Errorf("user %q: auth-provider is not supported", user)
		case authInfo.AuthProvider != nil && authInfo.AuthProvider.Name != "":
			return fmt.Errorf("user %q: auth-provider is not supported", user)
		case authInfo.Impersonate != "":
			return fmt.Errorf("user %q: impersonation is not supported", user)
		case authInfo.TokenFile != "" && strings.Contains(filepath.Clean(authInfo.TokenFile), serviceAccountTokenString):
			return fmt.Errorf("user %q: projected SA token cannot be requested", user)
		}
	}
	return nil
}
