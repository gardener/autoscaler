#!/bin/bash

# Copyright 2014 The Kubernetes Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -o errexit
set -o nounset
set -o pipefail

KUBE_ROOT=$(dirname "${BASH_SOURCE}")/..

go install golang.org/x/lint/golint@6edffad5e6160f5949cdefc81710b2706fbcd4f6 # latest commit, archived repo

go install github.com/tools/godep@ce0bfadeb516ab23c845a85c4b0eae421ec9614b # latest commit, archived repo

go install github.com/golangci/misspell/cmd/misspell@b565578a5ec9b815331bdae8f588021f7696ec6f # v0.8.0

# ex: ts=2 sw=2 et filetype=sh
