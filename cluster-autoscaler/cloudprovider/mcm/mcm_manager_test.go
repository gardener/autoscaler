/*
Copyright 2017 The Kubernetes Authors.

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

package mcm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	machinecodes "github.com/gardener/machine-controller-manager/pkg/util/provider/machinecodes/codes"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/machineutils"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	customfake "k8s.io/autoscaler/cluster-autoscaler/cloudprovider/mcm/fakeclient"
	"k8s.io/autoscaler/cluster-autoscaler/processors/nodegroupset"
	"k8s.io/autoscaler/cluster-autoscaler/utils/gpu"
	clientfeatures "k8s.io/client-go/features"
	clientfeaturestesting "k8s.io/client-go/features/testing"
	"k8s.io/utils/ptr"

	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/assert"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/autoscaler/cluster-autoscaler/cloudprovider"
	kubeletapis "k8s.io/kubelet/pkg/apis"
)

const (
	testProviderID         = "aws:///test-zone/i-real-machine"
	unregisteredProviderID = "requested://machine-1"
)

func TestBuildGenericLabels(t *testing.T) {
	var (
		instanceTypeC4Large = "c4.large"
		regionUSEast1       = "us-east-1"
		zoneUSEast1a        = "us-east-1a"
		testHostName        = "test-hostname"
	)

	labels := buildGenericLabels(&nodeTemplate{
		InstanceType: &instanceType{
			InstanceType:     instanceTypeC4Large,
			VCPU:             resource.MustParse("2"),
			Memory:           resource.MustParse("3840Mi"),
			EphemeralStorage: resource.MustParse("50378260Ki"),
		},
		Region: regionUSEast1,
		Zone:   zoneUSEast1a,
	}, testHostName)

	assert.Equal(t, cloudprovider.DefaultArch, labels[kubeletapis.LabelArch])
	assert.Equal(t, cloudprovider.DefaultArch, labels[apiv1.LabelArchStable])

	assert.Equal(t, cloudprovider.DefaultOS, labels[kubeletapis.LabelOS])
	assert.Equal(t, cloudprovider.DefaultOS, labels[apiv1.LabelOSStable])

	assert.Equal(t, instanceTypeC4Large, labels[apiv1.LabelInstanceType])
	assert.Equal(t, instanceTypeC4Large, labels[apiv1.LabelInstanceTypeStable])

	assert.Equal(t, regionUSEast1, labels[apiv1.LabelZoneRegion])
	assert.Equal(t, regionUSEast1, labels[apiv1.LabelZoneRegionStable])

	assert.Equal(t, zoneUSEast1a, labels[apiv1.LabelZoneFailureDomain])
	assert.Equal(t, zoneUSEast1a, labels[apiv1.LabelZoneFailureDomainStable])

	assert.Equal(t, testHostName, labels[apiv1.LabelHostname])
}

func TestGenerationOfCorrectZoneValueFromMCLabel(t *testing.T) {
	var (
		resultingZone string
		zoneA         = "zone-a"
		zoneB         = "zone-b"
		randomKey     = "random-key"
		randomValue   = "random-value"
	)

	// Basic test to get zone value
	resultingZone = getZoneValueFromMCLabels(map[string]string{
		apiv1.LabelZoneFailureDomainStable: zoneA,
	})
	assert.Equal(t, resultingZone, zoneA)

	// Prefer LabelZoneFailureDomainStable label over LabelZoneFailureDomain
	resultingZone = getZoneValueFromMCLabels(map[string]string{
		apiv1.LabelZoneFailureDomainStable: zoneA,
		apiv1.LabelZoneFailureDomain:       zoneB,
	})
	assert.Equal(t, resultingZone, zoneA)

	// Fallback to LabelZoneFailureDomain when LabelZoneFailureDomainStable is not found
	resultingZone = getZoneValueFromMCLabels(map[string]string{
		randomKey:                    randomValue,
		apiv1.LabelZoneFailureDomain: zoneB,
	})
	assert.Equal(t, resultingZone, zoneB)

	// When neither of the labels are found
	resultingZone = getZoneValueFromMCLabels(map[string]string{
		randomKey: randomValue,
	})
	assert.Equal(t, resultingZone, "")
}

func TestFilterNodes(t *testing.T) {
	var (
		node1 = &apiv1.Node{
			Status: apiv1.NodeStatus{
				Capacity: apiv1.ResourceList{
					"cpu":    resource.MustParse("2"),
					"memory": resource.MustParse("64Gi"),
				},
			},
		}
		node2 = &apiv1.Node{
			ObjectMeta: v1.ObjectMeta{
				Name: "real-node",
				Labels: map[string]string{
					apiv1.LabelInstanceTypeStable: testInstanceType,
				},
			},
			Spec: apiv1.NodeSpec{ProviderID: "real-machine"},
			Status: apiv1.NodeStatus{
				Capacity: apiv1.ResourceList{
					"cpu":    resource.MustParse("2"),
					"memory": resource.MustParse("64Gi"),
				},
			},
		}
		emptyNode = &apiv1.Node{}
	)
	fakeNode := node2.DeepCopy()
	fakeNode.Name = "random-node"
	machines := []*v1alpha1.Machine{{
		ObjectMeta: v1.ObjectMeta{
			Name:   "real-machine",
			Labels: map[string]string{v1alpha1.NodeLabelKey: node2.Name},
		},
	}}
	filteredNodes := filterOutNodes([]*apiv1.Node{
		node1,
		fakeNode,
		node2,
		emptyNode,
	}, machines, testInstanceType)

	assert.EqualValues(t, len(filteredNodes), 1)
	assert.Equal(t, filteredNodes, []*apiv1.Node{node2})
}

func TestValidateNodeTemplate(t *testing.T) {
	m5LargeType := createSampleInstanceType("m5.large", "sap.com/mana", resource.MustParse("300"))
	nt := v1alpha1.NodeTemplate{
		InstanceType: m5LargeType.InstanceType,
		Capacity:     make(apiv1.ResourceList),
	}
	err := validateNodeTemplate(&nt)
	assert.NotNil(t, err)
	assert.True(t, errors.Is(err, ErrInvalidNodeTemplate))

	nt.Region = "europe-west1"
	nt.Zone = nt.Region + "-b"

	err = validateNodeTemplate(&nt)
	assert.NotNil(t, err)
	assert.True(t, errors.Is(err, ErrInvalidNodeTemplate))

	if err != nil {
		t.Logf("error %s", err)
	}
}

func TestBuildNodeFromTemplate(t *testing.T) {
	m := &McmManager{}
	namePrefix := "bingo"
	m5LargeType := createSampleInstanceType("m5.large", "sap.com/mana", resource.MustParse("300"))
	labels := map[string]string{
		"weapon": "light-saber",
	}
	nt := nodeTemplate{
		InstanceType: m5LargeType,
		Architecture: ptr.To("amd64"),
		Labels:       labels,
	}
	nt.Region = "europe-west1"
	nt.Zone = nt.Region + "-b"
	node, err := m.buildNodeFromTemplate(namePrefix, &nt)
	assert.Nil(t, err)
	if err != nil {
		t.Logf("error %s", err)
	}
	assert.True(t, isSubset(labels, node.Labels), "labels should be a subset of node.Labels")
	for _, k := range []apiv1.ResourceName{apiv1.ResourceMemory, apiv1.ResourceCPU} {
		assert.Contains(t, node.Status.Capacity, k, "node.Status.Capacity should contain the mandatory resource named: %s", k)
	}

	// test with gpu resource
	gpuQuantity := resource.MustParse("4")
	nt.InstanceType.GPU = gpuQuantity
	node, err = m.buildNodeFromTemplate(namePrefix, &nt)
	assert.Nil(t, err)
	if err != nil {
		t.Logf("error %s", err)
	}
	for _, k := range []apiv1.ResourceName{apiv1.ResourceMemory, apiv1.ResourceCPU, gpu.ResourceNvidiaGPU} {
		assert.Contains(t, node.Status.Capacity, k, "node.Status.Capacity should contain the mandatory resource named: %s", k)
	}
	actualGpuQuantity, hasGpuResource := node.Status.Capacity[gpu.ResourceNvidiaGPU]
	assert.True(t, hasGpuResource, "node.Status.Capacity should have a gpu resource named %q", gpu.ResourceNvidiaGPU)
	if hasGpuResource {
		assert.Equal(t, gpuQuantity, actualGpuQuantity, "node.Status.Capacity should have gpu resource named %q with value %s instead of %s", gpu.ResourceDirectX, gpuQuantity, actualGpuQuantity)
	}
}

func TestRemoveKnownResources(t *testing.T) {
	resources := make(apiv1.ResourceList)
	for _, n := range knownResourceNames {
		resources[n] = *resource.NewQuantity(rand.Int64(), resource.DecimalSI)
	}
	customResources := make(apiv1.ResourceList)
	customResources["resource.com/dongle"] = resource.MustParse("50")
	customResources["quantum.com/memory"] = resource.MustParse("100Gi")

	allResources := resources.DeepCopy()
	maps.Copy(allResources, customResources)

	extendedResources := removeKnownResources(allResources)
	t.Logf("TestRemoveKnownResources obtained: %+v", extendedResources)
	assert.Equal(t, customResources, extendedResources)
}

func TestComputeScaledownData(t *testing.T) {
	t.Run("simple", func(t *testing.T) {
		initialReplicas := int32(2)
		md := newMachineDeployments(1, initialReplicas, nil, nil, nil)[0]
		md.Annotations = map[string]string{}

		machineNamesForDeletion := []string{"n1"}
		data := computeScaleDownData(md, machineNamesForDeletion)
		assert.Equal(t, strings.Split(createMachinesTriggeredForDeletionAnnotValue(machineNamesForDeletion, time.Now().Format(time.RFC3339)), "~")[0], strings.Split(data.RevisedMachineDeployment.Annotations[machineutils.TriggerDeletionByMCM], "~")[0])
		assert.Equal(t, len(machineNamesForDeletion), data.RevisedScaledownAmount)
		assert.Equal(t, int32(2-len(machineNamesForDeletion)), data.RevisedMachineDeployment.Spec.Replicas)
	})

	t.Run("single-duplicate", func(t *testing.T) {
		initialReplicas := 2
		md := newMachineDeployments(1, int32(initialReplicas), nil, nil, nil)[0]
		md.Annotations = map[string]string{}

		machineNamesForDeletion := []string{"n1"}
		data := computeScaleDownData(md, machineNamesForDeletion)
		assert.Equal(t, strings.Split(createMachinesTriggeredForDeletionAnnotValue(machineNamesForDeletion, time.Now().Format(time.RFC3339)), "~")[0], strings.Split(data.RevisedMachineDeployment.Annotations[machineutils.TriggerDeletionByMCM], "~")[0])
		assert.Equal(t, len(machineNamesForDeletion), data.RevisedScaledownAmount)

		expectedReplicas := int32(initialReplicas - len(machineNamesForDeletion))
		assert.Equal(t, expectedReplicas, data.RevisedMachineDeployment.Spec.Replicas)

		md = data.RevisedMachineDeployment
		// repeating computeScaleDownData for same machineNamesForDeletion should have 0 RevisedScaledownAmount, empty RevisedToBeDeletedMachineNames, and nil RevisedMachineDeployment
		data = computeScaleDownData(md, machineNamesForDeletion)
		assert.Equal(t, 0, data.RevisedScaledownAmount)
		assert.Empty(t, data.RevisedToBeDeletedMachineNames)
		assert.Nil(t, data.RevisedMachineDeployment)

	})

	t.Run("multi-duplicates", func(t *testing.T) {
		initialReplicas := 3
		md := newMachineDeployments(1, int32(initialReplicas), nil, nil, nil)[0]
		md.Annotations = map[string]string{}

		machineNamesForDeletion := []string{"n1", "n2"}
		data := computeScaleDownData(md, machineNamesForDeletion)
		assert.Equal(t, len(machineNamesForDeletion), data.RevisedScaledownAmount)
		expectedReplicas := int32(initialReplicas - len(machineNamesForDeletion))
		assert.Equal(t, expectedReplicas, data.RevisedMachineDeployment.Spec.Replicas)

		md = data.RevisedMachineDeployment
		// repeating computeScaleDownData for same machineNamesForDeletion should have 0 RevisedScaledownAmount, empty RevisedToBeDeletedMachineNames, and nil RevisedMachineDeployment
		data = computeScaleDownData(md, machineNamesForDeletion)
		assert.Equal(t, 0, data.RevisedScaledownAmount)
		assert.Empty(t, data.RevisedToBeDeletedMachineNames)
		assert.Nil(t, data.RevisedMachineDeployment)

	})

	t.Run("overlapping", func(t *testing.T) {
		initialReplicas := 5
		md := newMachineDeployments(1, int32(initialReplicas), nil, nil, nil)[0]
		md.Annotations = map[string]string{}

		machineNamesForDeletion := sets.New("n1", "n2")
		data := computeScaleDownData(md, machineNamesForDeletion.UnsortedList())
		assert.Equal(t, len(machineNamesForDeletion), data.RevisedScaledownAmount)
		expectedReplicas := int32(initialReplicas - len(machineNamesForDeletion))
		assert.Equal(t, expectedReplicas, data.RevisedMachineDeployment.Spec.Replicas)

		newMachineNamesForDeletion := sets.New("n2", "n3", "n4")
		md = data.RevisedMachineDeployment
		data = computeScaleDownData(md, newMachineNamesForDeletion.UnsortedList())
		assert.NotNil(t, data.RevisedMachineDeployment)
		uniqueMachinesNamesForDeletion := newMachineNamesForDeletion.Difference(machineNamesForDeletion)
		assert.Equal(t, uniqueMachinesNamesForDeletion.Len(), data.RevisedScaledownAmount)
		assert.Equal(t, uniqueMachinesNamesForDeletion, data.RevisedToBeDeletedMachineNames)
		expectedReplicas = int32(initialReplicas - machineNamesForDeletion.Union(newMachineNamesForDeletion).Len())
		assert.Equal(t, expectedReplicas, data.RevisedMachineDeployment.Spec.Replicas)

	})
}

func TestGetMachineDeploymentNodeTemplateIgnoresUnmatchedNode(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	var (
		mccCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:    resource.MustParse("2"),
			apiv1.ResourceMemory: resource.MustParse("8Gi"),
			"gpu":                resource.MustParse("0"),
		}
		fakeCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:             resource.MustParse("2m"),
			apiv1.ResourceMemory:          resource.MustParse("10Mi"),
			"example.com/forged-capacity": resource.MustParse("99"),
		}
		realCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:    resource.MustParse("4"),
			apiv1.ResourceMemory: resource.MustParse("16Gi"),
		}

		testMCC = &v1alpha1.MachineClass{
			ObjectMeta: v1.ObjectMeta{Name: "machineclass-1", Namespace: testNamespace},
			NodeTemplate: &v1alpha1.NodeTemplate{
				InstanceType: testInstanceType,
				Region:       "test-region",
				Zone:         "test-zone",
				Capacity:     mccCapacity,
			},
		}
	)

	testMCD := newMachineDeployments(1, 2, nil, nil, nil)[0]
	testMCD.Spec.Template.Spec.NodeTemplateSpec.Labels = map[string]string{nodegroupset.LabelWorkerPool: labelTestPool}

	realNode := newNode("node-1", testProviderID)
	realNode.Status.Capacity = realCapacity

	fakeNode := newNode("fake-node", testProviderID)
	fakeNode.Status.Capacity = fakeCapacity

	fakePlaceholderNode := newNode("fake-node", unregisteredProviderID)
	fakePlaceholderNode.Status.Capacity = fakeCapacity

	type data struct {
		name             string
		setupNodes       []*apiv1.Node
		expectedCapacity apiv1.ResourceList
	}

	commonSetup := setup{
		machines:           []*v1alpha1.Machine{newMachine("machine-1", testProviderID, nil, testMCD.Name, "machineset-1", "", true)},
		machineSets:        newMachineSets(1, testMCD.Name),
		machineDeployments: []*v1alpha1.MachineDeployment{testMCD},
		machineClasses:     []*v1alpha1.MachineClass{testMCC},
		nodeGroups:         []string{nodeGroup1},
	}

	table := []data{
		{
			name:             "uses mcc resources when unrelated node copies the cloud provider ID",
			setupNodes:       []*apiv1.Node{fakeNode},
			expectedCapacity: mccCapacity,
		},
		{
			name:             "uses mcc resources when unrelated node claims a placeholder machine-name provider ID",
			setupNodes:       []*apiv1.Node{fakePlaceholderNode},
			expectedCapacity: mccCapacity,
		},
		{
			name:             "uses real node resources when unrelated node copies the cloud provider ID",
			setupNodes:       []*apiv1.Node{fakeNode, realNode},
			expectedCapacity: realCapacity,
		},
		{
			name:             "uses real node resources when unrelated node claims a placeholder machine-name provider ID",
			setupNodes:       []*apiv1.Node{fakePlaceholderNode, realNode},
			expectedCapacity: realCapacity,
		},
	}

	for _, entry := range table {
		t.Run(entry.name, func(t *testing.T) {
			g := NewWithT(t)

			stop := make(chan struct{})
			setup := commonSetup
			setup.nodes = entry.setupNodes
			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, setup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			defer close(stop)
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			template, err := m.GetMachineDeploymentNodeTemplate(testMCD.Name)
			g.Expect(err).To(BeNil())

			g.Expect(template).ToNot(BeNil())
			g.Expect(template.InstanceType).ToNot(BeNil())

			g.Expect(template.InstanceType.VCPU.Cmp(*entry.expectedCapacity.Cpu())).To(BeZero())
			g.Expect(template.InstanceType.Memory.Cmp(*entry.expectedCapacity.Memory())).To(BeZero())
			g.Expect(template.InstanceType.ExtendedResources).ToNot(HaveKey(apiv1.ResourceName("example.com/forged-capacity")))
		})
	}
}

func TestGetMachineInfoRequiresMatchingNodeName(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	type data struct {
		name                string
		setup               setup
		node                *apiv1.Node
		machineHasNodeLabel bool
		expectedInfo        *machineInfo
	}
	matchingInfo := &machineInfo{
		Key:      types.NamespacedName{Namespace: testNamespace, Name: "machine-1"},
		NodeName: "node-1",
	}
	table := []data{
		{
			name:                "registered node",
			node:                newNode("node-1", testProviderID),
			machineHasNodeLabel: true,
			expectedInfo:        matchingInfo,
		},
		{
			name:                "unregistered node",
			node:                newNode("node-1", unregisteredProviderID),
			machineHasNodeLabel: false,
			expectedInfo:        matchingInfo,
		},
		{
			name:                "random name with registered provider ID",
			node:                newNode("random-node", testProviderID),
			machineHasNodeLabel: true,
		},
		{
			name:                "random name with machine-name provider ID",
			node:                newNode("random-node", unregisteredProviderID),
			machineHasNodeLabel: true,
		},
		{
			name:                "recorded node name with different provider ID",
			node:                newNode("node-1", "aws:///test-zone/i-other-machine"),
			machineHasNodeLabel: true,
		},
	}

	for _, entry := range table {
		entry.setup = setup{
			nodes:    []*apiv1.Node{entry.node},
			machines: []*v1alpha1.Machine{newMachine("machine-1", testProviderID, nil, "machinedeployment-1", "machineset-1", "", entry.machineHasNodeLabel)},
		}
		t.Run(entry.name, func(t *testing.T) {
			g := NewWithT(t)

			stop := make(chan struct{})
			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&entry.setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, entry.setup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			defer close(stop)
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			info, err := m.getMachineInfo(entry.node)
			g.Expect(err).To(BeNil())
			if entry.expectedInfo != nil {
				g.Expect(info).To(Equal(entry.expectedInfo))
			} else {
				g.Expect(info).To(BeNil())
			}
		})
	}
}

func TestDeleteNodesRejectsUnmatchedNodeName(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	type data struct {
		name        string
		nodes       []*apiv1.Node
		deleteFunc  func(*nodeGroup, []*apiv1.Node) error
		expectedErr error
	}

	table := []data{
		{
			name:        "DeleteNodes rejects an unrelated node with a matching cloud provider ID",
			nodes:       []*apiv1.Node{newNode("fake-node", testProviderID)},
			deleteFunc:  (*nodeGroup).DeleteNodes,
			expectedErr: fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
		},
		{
			name:        "DeleteNodes rejects an unrelated node with a placeholder machine-name provider ID",
			nodes:       []*apiv1.Node{newNode("fake-node", unregisteredProviderID)},
			deleteFunc:  (*nodeGroup).DeleteNodes,
			expectedErr: fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
		},
		{
			name:        "ForceDeleteNodes rejects an unrelated node with a matching cloud provider ID",
			nodes:       []*apiv1.Node{newNode("fake-node", testProviderID)},
			deleteFunc:  (*nodeGroup).ForceDeleteNodes,
			expectedErr: fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
		},
		{
			name:        "ForceDeleteNodes rejects an unrelated node with a placeholder machine-name provider ID",
			nodes:       []*apiv1.Node{newNode("fake-node", unregisteredProviderID)},
			deleteFunc:  (*nodeGroup).ForceDeleteNodes,
			expectedErr: fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
		},
	}

	for _, entry := range table {
		t.Run(entry.name, func(t *testing.T) {
			g := NewWithT(t)
			stop := make(chan struct{})

			testSetup := setup{
				machines:           []*v1alpha1.Machine{newMachine("machine-1", testProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				nodes:              entry.nodes,
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			}

			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&testSetup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, testSetup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			defer close(stop)
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			trackers.TargetCore.SetFailAtFakeResourceActions(testSetup.targetCoreFakeResourceActions)
			trackers.ControlMachine.SetFailAtFakeResourceActions(testSetup.controlMachineFakeResourceActions)
			group, err := buildNodeGroupFromSpec(testSetup.nodeGroups[0], m)
			g.Expect(err).ToNot(HaveOccurred())

			err = entry.deleteFunc(group, testSetup.nodes)
			g.Expect(err).To(Equal(entry.expectedErr))
			// Unconsumed fake responses prove no deletion or cordoning update was attempted.
			g.Expect(testSetup.controlMachineFakeResourceActions.MachineDeployment.Update.IsFakingEnabled()).To(BeTrue())
			g.Expect(testSetup.targetCoreFakeResourceActions.Node.Update.IsFakingEnabled()).To(BeTrue())

			deployment, err := m.machineClient.MachineDeployments(m.namespace).Get(context.Background(), "machinedeployment-1", v1.GetOptions{})
			g.Expect(err).ToNot(HaveOccurred())

			g.Expect(deployment.Annotations).ToNot(HaveKey(machineutils.TriggerDeletionByMCM))

			machine, err := m.machineClient.Machines(m.namespace).Get(context.Background(), "machine-1", v1.GetOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(machine.DeletionTimestamp).To(BeNil())

			node, err := m.nodeInterface.Get(context.Background(), testSetup.nodes[0].Name, v1.GetOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(node.Spec.Unschedulable).To(BeFalse())
		})
	}
}

func createSampleInstanceType(instanceTypeName string, customResourceName apiv1.ResourceName, customResourceQuantity resource.Quantity) *instanceType {
	awsM5Large := AWSInstanceTypes[instanceTypeName]
	extendedResources := make(apiv1.ResourceList)
	extendedResources[customResourceName] = customResourceQuantity
	iType := &instanceType{
		InstanceType:      awsM5Large.InstanceType,
		VCPU:              awsM5Large.VCPU,
		Memory:            awsM5Large.Memory,
		GPU:               awsM5Large.GPU,
		ExtendedResources: extendedResources,
	}
	return iType
}

func isSubset[K comparable, V comparable](map1, map2 map[K]V) bool {
	for k, v := range map1 {
		if val, ok := map2[k]; !ok || val != v {
			return false
		}
	}
	return true
}

func TestMcmManagerRefresh(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	credentialStatus := &v1alpha1.MachineDeploymentStatus{
		FailedMachines: []*v1alpha1.MachineSummary{
			{
				Name:          "machine-1",
				LastOperation: v1alpha1.LastOperation{ErrorCode: machinecodes.Unauthenticated.String()},
			},
		},
	}
	table := []struct {
		name                string
		setup               setup
		isSuspendScalingErr bool
		err                 error
	}{
		{
			name: "should return nil when all node groups are healthy",
			setup: setup{
				nodes:              newNodes(1, "fakeID"),
				machines:           newMachines(1, "fakeID", nil, "machinedeployment-1", "machineset-1", []string{"1"}),
				machineDeployments: newMachineDeployments(1, 1, nil, nil, nil),
				nodeGroups:         []string{nodeGroup2},
				mcmDeployment:      newMCMDeployment(1),
			},
			err: nil,
		},
		{
			name: "should return ErrSuspendScaling when the single node group has a credential issue",
			setup: setup{
				nodes:              newNodes(1, "fakeID"),
				machines:           newMachines(1, "fakeID", nil, "machinedeployment-1", "machineset-1", []string{"1"}),
				machineDeployments: newMachineDeployments(1, 1, credentialStatus, nil, nil),
				nodeGroups:         []string{nodeGroup2},
				mcmDeployment:      newMCMDeployment(1),
			},
			isSuspendScalingErr: true,
		},
		{
			name: "should return ErrSuspendScaling when one of multiple node groups has a credential issue",
			setup: setup{
				nodes:    newNodes(1, "fakeID"),
				machines: newMachines(1, "fakeID", nil, "machinedeployment-1", "machineset-1", []string{"1"}),
				// two MCDs: machinedeployment-1 is healthy, machinedeployment-2 has a credential issue
				machineDeployments: func() []*v1alpha1.MachineDeployment {
					mcds := append(newMachineDeployments(1, 1, nil, nil, nil), newMachineDeployments(1, 1, credentialStatus, nil, nil)...)
					mcds[1].Name = "machinedeployment-2"
					return mcds
				}(),
				nodeGroups:    []string{nodeGroup2, nodeGroup3},
				mcmDeployment: newMCMDeployment(1),
			},
			isSuspendScalingErr: true,
		},
		{
			name: "should return a non-suspend error when the MachineDeployment for a node group is not found",
			setup: setup{
				nodes:              newNodes(1, "fakeID"),
				machines:           newMachines(1, "fakeID", nil, "machinedeployment-1", "machineset-1", []string{"1"}),
				machineDeployments: []*v1alpha1.MachineDeployment{},
				nodeGroups:         []string{nodeGroup2},
				mcmDeployment:      newMCMDeployment(1),
			},
			err: fmt.Errorf(`unable to fetch MachineDeployment object "machinedeployment-1", Error: machinedeployment.machine.sapcloud.io "machinedeployment-1" not found`),
		},
	}
	for _, entry := range table {
		entry := entry
		t.Run(entry.name, func(t *testing.T) {
			t.Parallel()
			stop := make(chan struct{})
			defer close(stop)
			controlMachineObjects, targetCoreObjects, appsControlObjects := setupEnv(&entry.setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, entry.setup.nodeGroups, controlMachineObjects, targetCoreObjects, appsControlObjects)
			defer trackers.Stop()
			waitForCacheSync(t, stop, hasSyncedCacheFns)
			err := m.Refresh()
			if entry.isSuspendScalingErr {
				assert.True(t, errors.Is(err, ErrSuspendScaling))
			} else if entry.err != nil {
				assert.ErrorContains(t, err, entry.err.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
