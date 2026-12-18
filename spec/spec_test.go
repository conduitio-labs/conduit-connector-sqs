// Copyright © 2024 Meroxa, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package spec

import (
	"os"
	"testing"

	"github.com/matryer/is"
)

// TestSpec_IsTheRootSpec: the binary compiles in spec/connector.yaml, while the
// registry and the docs read the root connector.yaml that make generate writes.
// They were two files that drifted (the embedded one was last regenerated for
// SDK v0.13.2), and the binary's defaults, such as sdk.batch.size, differed from
// what the root file said. make generate copies the root file here, and this test
// fails when the copy is not current.
func TestSpec_IsTheRootSpec(t *testing.T) {
	is := is.New(t)

	root, err := os.ReadFile("../connector.yaml")
	is.NoErr(err)
	embedded, err := os.ReadFile("connector.yaml")
	is.NoErr(err)

	is.Equal(string(embedded), string(root)) // run make generate
}
