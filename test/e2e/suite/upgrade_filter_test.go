// Copyright Amazon.com Inc. or its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package suite

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/aws/eks-hybrid/internal/creds"
)

const upgradeOSLabelsFilename = "nodeadm-upgrade-os-labels.txt"

func TestNodeadmUpgradeOSLabels(t *testing.T) {
	labels := readUpgradeOSLabels(t)
	matrix := OSProviderList(CredentialProviders(), "us-west-2")

	if err := validateUpgradeOSLabels(labels, matrix); err != nil {
		t.Fatalf("default nodeadm upgrade OS labels are invalid: %v", err)
	}

	t.Run("rejects stale label", func(t *testing.T) {
		staleLabels := append([]string{}, labels...)
		for index, label := range staleLabels {
			if label == "rhel9-amd64" {
				staleLabels[index] = "rhel8-amd64"
				break
			}
		}
		if err := validateUpgradeOSLabels(staleLabels, matrix); err == nil {
			t.Fatal("expected stale label validation to fail")
		}
	})

	t.Run("rejects extra valid label", func(t *testing.T) {
		extraLabels := append([]string{}, labels...)
		extraLabels = append(extraLabels, "ubuntu2404-amd64")
		if err := validateUpgradeOSLabels(extraLabels, matrix); err == nil {
			t.Fatal("expected extra label validation to fail")
		}
	})

	t.Run("rejects duplicate label", func(t *testing.T) {
		if _, err := parseUpgradeOSLabels("ubuntu2204-amd64\nubuntu2204-amd64\n"); err == nil {
			t.Fatal("expected duplicate label validation to fail")
		}
	})

	t.Run("rejects empty label", func(t *testing.T) {
		if _, err := parseUpgradeOSLabels("ubuntu2204-amd64\n\nal23-arm64\n"); err == nil {
			t.Fatal("expected empty label validation to fail")
		}
	})

	t.Run("rejects surrounding whitespace", func(t *testing.T) {
		if _, err := parseUpgradeOSLabels(" ubuntu2204-amd64\n"); err == nil {
			t.Fatal("expected whitespace validation to fail")
		}
	})

	t.Run("requires every OS and architecture pair", func(t *testing.T) {
		withoutRHELARM := make([]string, 0, len(labels))
		for _, label := range labels {
			if label != "rhel9-arm64" {
				withoutRHELARM = append(withoutRHELARM, label)
			}
		}
		if err := validateUpgradeOSLabels(withoutRHELARM, matrix); err == nil {
			t.Fatal("expected missing family and architecture pair validation to fail")
		}
	})

	t.Run("requires both credential providers", func(t *testing.T) {
		withoutIAMRolesAnywhere := make([]OSProvider, 0, len(matrix))
		for _, entry := range matrix {
			if entry.OS.Name() == labels[0] && entry.Provider.Name() == creds.IamRolesAnywhereCredentialProvider {
				continue
			}
			withoutIAMRolesAnywhere = append(withoutIAMRolesAnywhere, entry)
		}
		if err := validateUpgradeOSLabels(labels, withoutIAMRolesAnywhere); err == nil {
			t.Fatal("expected missing credential provider validation to fail")
		}
	})
}

func readUpgradeOSLabels(t *testing.T) []string {
	t.Helper()

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("getting test working directory: %v", err)
	}
	labelsPath := filepath.Join(workingDirectory, "..", "..", "..", "hack", upgradeOSLabelsFilename)
	contents, err := os.ReadFile(labelsPath)
	if err != nil {
		t.Fatalf("reading nodeadm upgrade OS labels from %s: %v", labelsPath, err)
	}
	labels, err := parseUpgradeOSLabels(string(contents))
	if err != nil {
		t.Fatalf("parsing nodeadm upgrade OS labels from %s: %v", labelsPath, err)
	}
	return labels
}

func parseUpgradeOSLabels(contents string) ([]string, error) {
	contents = strings.TrimSuffix(contents, "\n")
	lines := strings.Split(contents, "\n")
	labels := make([]string, 0, len(lines))
	seen := map[string]bool{}
	problems := []string{}

	for index, line := range lines {
		switch {
		case line == "":
			problems = append(problems, fmt.Sprintf("line %d is empty", index+1))
		case strings.TrimSpace(line) != line:
			problems = append(problems, fmt.Sprintf("line %d has surrounding whitespace", index+1))
		case seen[line]:
			problems = append(problems, fmt.Sprintf("line %d duplicates %q", index+1, line))
		default:
			seen[line] = true
			labels = append(labels, line)
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return labels, nil
}

func validateUpgradeOSLabels(labels []string, matrix []OSProvider) error {
	availablePairs := map[string]map[creds.CredentialProvider]bool{}
	for _, entry := range matrix {
		label := entry.OS.Name()
		if availablePairs[label] == nil {
			availablePairs[label] = map[creds.CredentialProvider]bool{}
		}
		availablePairs[label][entry.Provider.Name()] = true
	}

	availableLabels := make([]string, 0, len(availablePairs))
	for label := range availablePairs {
		availableLabels = append(availableLabels, label)
	}
	sort.Strings(availableLabels)

	problems := []string{}
	if len(labels) != 6 {
		problems = append(problems, fmt.Sprintf("expected exactly 6 upgrade OS labels, got %d", len(labels)))
	}
	coverage := map[string]map[string]bool{}
	for _, label := range labels {
		providers, exists := availablePairs[label]
		if !exists {
			problems = append(problems, fmt.Sprintf("label %q is missing; available labels: %s", label, strings.Join(availableLabels, ", ")))
			continue
		}
		for _, provider := range []creds.CredentialProvider{
			creds.SsmCredentialProvider,
			creds.IamRolesAnywhereCredentialProvider,
		} {
			if !providers[provider] {
				problems = append(problems, fmt.Sprintf("label %q is missing provider %q", label, provider))
			}
		}

		family := upgradeOSFamily(label)
		architecture := upgradeOSArchitecture(label)
		if family == "" || architecture == "" {
			problems = append(problems, fmt.Sprintf("label %q is not a plain Ubuntu, RHEL, or Amazon Linux architecture label", label))
			continue
		}
		if coverage[family] == nil {
			coverage[family] = map[string]bool{}
		}
		coverage[family][architecture] = true
	}

	for _, family := range []string{"ubuntu", "rhel", "amazon-linux"} {
		for _, architecture := range []string{"amd64", "arm64"} {
			if !coverage[family][architecture] {
				problems = append(problems, fmt.Sprintf("missing %s %s upgrade coverage", family, architecture))
			}
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

func upgradeOSFamily(label string) string {
	switch {
	case strings.HasPrefix(label, "ubuntu"):
		return "ubuntu"
	case strings.HasPrefix(label, "rhel"):
		return "rhel"
	case strings.HasPrefix(label, "al"):
		return "amazon-linux"
	default:
		return ""
	}
}

func upgradeOSArchitecture(label string) string {
	switch {
	case strings.HasSuffix(label, "-amd64"):
		return "amd64"
	case strings.HasSuffix(label, "-arm64"):
		return "arm64"
	default:
		return ""
	}
}
