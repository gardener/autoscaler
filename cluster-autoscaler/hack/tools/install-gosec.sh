#!/usr/bin/env bash
#
# SPDX-FileCopyrightText: Contributors to the Gardener project
#
# SPDX-License-Identifier: Apache-2.0

set -e

echo "> Installing gosec"

TOOLS_BIN_DIR=${TOOLS_BIN_DIR:-$(dirname $0)/bin}
if [[ ! -d $TOOLS_BIN_DIR ]]; then
  mkdir -p $TOOLS_BIN_DIR
fi

platform=$(uname -s | tr '[:upper:]' '[:lower:]')
version=$GOSEC_VERSION
echo "gosec version:$GOSEC_VERSION"
case $(uname -m) in
  aarch64 | arm64)
    arch="arm64"
    ;;
  x86_64)
    arch="amd64"
    ;;
  *)
    echo "Unknown architecture"
    exit 1
    ;;
esac

# FORK-CHANGE : SHA256 checksums for gosec ${version} — update when bumping GOSEC_VERSION in tools.mk
declare -A checksums=(
  ["darwin_amd64"]="ae87db4b077398474e4ecc70a7e4568bf3ecab1697894f0e9cdfb62e5d2ec8e8"
  ["darwin_arm64"]="8a7c86702a4fb1e0c02cc8b289ea5fc252afd756b047c77baaf3b243846f9aa4"
  ["linux_amd64"]="ca099f42e37bc8f98ae54c23238e2b81b973c6d6a60c25c34da03f0292af0f32"
  ["linux_arm64"]="fc1b7713a59093b50a9e7329a774a98ba4c2f89b6a7a8b0e305d6d228e86560b"
  ["linux_ppc64le"]="4bc3f854462636f699e4837c9477a047a137bf620947d39a1bb2b3281e583889"
  ["linux_s390x"]="f0828bdd7e59ef2e1324d9a6d81e55e670d35c962ac96cf8e6e9ac5e0fef7a67"
)

key="${platform}_${arch}"
expected_sha256="${checksums[$key]}"
if [[ -z "$expected_sha256" ]]; then
  echo "No checksum available for platform: ${key}"
  exit 1
fi

archive_name="gosec_${version#v}_${platform}_${arch}"
file_name="${archive_name}.tar.gz"

temp_dir="$(mktemp -d)"
function cleanup {
  rm -rf "${temp_dir}"
}
trap cleanup EXIT ERR INT TERM
echo "Downloading from: https://github.com/securego/gosec/releases/download/${version}/${file_name}"
curl -L -o ${temp_dir}/${file_name} "https://github.com/securego/gosec/releases/download/${version}/${file_name}"
# FORK-CHANGE : verify the downloaded file against the pinned SHA256 for this platform/arch; aborts on mismatch
echo "${expected_sha256}  ${temp_dir}/${file_name}" | sha256sum --check

tar -xzm -C "${temp_dir}" -f "${temp_dir}/${file_name}"
mv "${temp_dir}/gosec" $TOOLS_BIN_DIR
chmod +x $TOOLS_BIN_DIR/gosec
