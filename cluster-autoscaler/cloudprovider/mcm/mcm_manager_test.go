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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/autoscaler/cluster-autoscaler/cloudprovider"
	kubeletapis "k8s.io/kubelet/pkg/apis"
)

const (
	nodeNameTestProviderID = "aws:///test-zone/i-real-machine"
	labelTestPool          = "test-pool"
	testInstanceType       = "test-instance-type"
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
	type action struct {
		mcdName string
	}
	type expect struct {
		instanceType string
		capacity     apiv1.ResourceList
		err          error
	}
	type data struct {
		name   string
		setup  setup
		action action
		expect expect
	}

	var (
		mccCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:    resource.MustParse("2"),
			apiv1.ResourceMemory: resource.MustParse("8Gi"),
			"gpu":                resource.MustParse("0"),
		}
		fakeCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:             resource.MustParse("90"),
			apiv1.ResourceMemory:          resource.MustParse("100Gi"),
			"example.com/forged-capacity": resource.MustParse("999"),
		}
		realCapacity = apiv1.ResourceList{
			apiv1.ResourceCPU:    resource.MustParse("4"),
			apiv1.ResourceMemory: resource.MustParse("16Gi"),
		}
	)

	mcc := &v1alpha1.MachineClass{
		ObjectMeta: metav1.ObjectMeta{Name: "machineclass-1", Namespace: testNamespace},
		NodeTemplate: &v1alpha1.NodeTemplate{
			InstanceType: testInstanceType,
			Region:       "test-region",
			Zone:         "test-zone",
			Capacity:     mccCapacity,
		},
	}

	testMCD := newMachineDeployments(1, 2, nil, nil, nil)[0]
	testMCD.Spec.Template.Spec.NodeTemplateSpec.Labels = map[string]string{nodegroupset.LabelWorkerPool: labelTestPool}

	fakeNode := newNode("fake-node", nodeNameTestProviderID)
	fakeNode.Labels = map[string]string{
		apiv1.LabelInstanceTypeStable: testInstanceType,
		nodegroupset.LabelWorkerPool:  labelTestPool,
	}
	fakeNode.Status.Capacity = fakeCapacity

	realNode := fakeNode.DeepCopy()
	realNode.Name = "node-1"
	realNode.Status.Capacity = realCapacity

	fakePlaceholderNode := fakeNode.DeepCopy()
	fakePlaceholderNode.Spec.ProviderID = "requested://machine-1"
	fakeMachineNameNode := fakeNode.DeepCopy()
	fakeMachineNameNode.Spec.ProviderID = "machine-1"

	table := []data{
		{
			name: "uses MachineClass resources when an unrelated node copies the cloud provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakeNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     mccCapacity,
			},
		},
		{
			name: "uses real node resources when an unrelated node copies the cloud provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakeNode.DeepCopy(), realNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     realCapacity,
			},
		},
		{
			name: "uses MachineClass resources when an unrelated node claims a placeholder machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakePlaceholderNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     mccCapacity,
			},
		},
		{
			name: "uses real node resources when an unrelated node claims a placeholder machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakePlaceholderNode.DeepCopy(), realNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     realCapacity,
			},
		},
		{
			name: "uses MachineClass resources when an unrelated node claims a bare machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakeMachineNameNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     mccCapacity,
			},
		},
		{
			name: "uses real node resources when an unrelated node claims a bare machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{fakeMachineNameNode.DeepCopy(), realNode.DeepCopy()},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, testMCD.Name, "machineset-1", "", true)},
				machineSets:        newMachineSets(1, testMCD.Name),
				machineDeployments: []*v1alpha1.MachineDeployment{testMCD.DeepCopy()},
				machineClasses:     []*v1alpha1.MachineClass{mcc.DeepCopy()},
				nodeGroups:         []string{nodeGroup1},
			},
			action: action{mcdName: testMCD.Name},
			expect: expect{
				instanceType: mcc.NodeTemplate.InstanceType,
				capacity:     realCapacity,
			},
		},
	}

	for _, entry := range table {
		entry := entry
		t.Run(entry.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			stop := make(chan struct{})
			defer close(stop)
			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&entry.setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, entry.setup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			template, err := m.GetMachineDeploymentNodeTemplate(entry.action.mcdName)
			if entry.expect.err != nil {
				g.Expect(err).To(Equal(entry.expect.err))
			} else {
				g.Expect(err).To(BeNil())
			}

			g.Expect(template).ToNot(BeNil())
			g.Expect(template.InstanceType).ToNot(BeNil())
			g.Expect(template.InstanceType.InstanceType).To(Equal(entry.expect.instanceType))
			g.Expect(template.InstanceType.VCPU.Cmp(*entry.expect.capacity.Cpu())).To(BeZero())
			g.Expect(template.InstanceType.Memory.Cmp(*entry.expect.capacity.Memory())).To(BeZero())
			g.Expect(template.InstanceType.ExtendedResources).ToNot(HaveKey(apiv1.ResourceName("example.com/forged-capacity")))
		})
	}
}

func TestGetMachineInfoRequiresMatchingNodeName(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	type action struct {
		node *apiv1.Node
	}
	type expect struct {
		info *machineInfo
		err  error
	}
	type data struct {
		name   string
		setup  setup
		action action
		expect expect
	}
	matchingInfo := &machineInfo{
		Key:      types.NamespacedName{Namespace: testNamespace, Name: "machine-1"},
		NodeName: "node-1",
	}
	table := []data{
		{name: "registered node", action: action{node: newNode("node-1", nodeNameTestProviderID)}, expect: expect{info: matchingInfo}},
		{name: "placeholder node", action: action{node: newNode("node-1", "requested://machine-1")}, expect: expect{info: matchingInfo}},
		{name: "node with bare machine-name provider ID", action: action{node: newNode("node-1", "machine-1")}, expect: expect{info: matchingInfo}},
		{name: "random name with registered provider ID", action: action{node: newNode("random-node", nodeNameTestProviderID)}},
		{name: "random name with machine-name provider ID", action: action{node: newNode("random-node", "requested://machine-1")}},
		{name: "random name with bare machine-name provider ID", action: action{node: newNode("random-node", "machine-1")}},
		{name: "recorded node name with different provider ID", action: action{node: newNode("node-1", "aws:///test-zone/i-other-machine")}},
	}

	for _, entry := range table {
		entry := entry
		entry.setup = setup{
			nodes:              []*apiv1.Node{entry.action.node},
			machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
			machineSets:        newMachineSets(1, "machinedeployment-1"),
			machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
			nodeGroups:         []string{nodeGroup1},
		}
		t.Run(entry.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			stop := make(chan struct{})
			defer close(stop)
			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&entry.setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, entry.setup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			info, err := m.getMachineInfo(entry.action.node)
			if entry.expect.err != nil {
				g.Expect(err).To(Equal(entry.expect.err))
			} else {
				g.Expect(err).To(BeNil())
			}
			if entry.expect.info != nil {
				g.Expect(info).To(Equal(entry.expect.info))
			} else {
				g.Expect(info).To(BeNil())
			}
		})
	}
}

func TestDeleteNodesRejectsUnmatchedNodeName(t *testing.T) {
	clientfeaturestesting.SetFeatureDuringTest(t, clientfeatures.WatchListClient, false)
	type action struct {
		nodes  []*apiv1.Node
		delete func(*nodeGroup, []*apiv1.Node) error
	}
	type expect struct {
		mdName      string
		mdReplicas  int32
		machineName string
		err         error
	}
	type data struct {
		name   string
		setup  setup
		action action
		expect expect
	}
	table := []data{
		{
			name: "DeleteNodes rejects an unrelated node with a matching cloud provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", nodeNameTestProviderID)},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", nodeNameTestProviderID)},
				delete: (*nodeGroup).DeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
		{
			name: "DeleteNodes rejects an unrelated node with a placeholder machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", "requested://machine-1")},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", "requested://machine-1")},
				delete: (*nodeGroup).DeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
		{
			name: "DeleteNodes rejects an unrelated node with a bare machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", "machine-1")},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", "machine-1")},
				delete: (*nodeGroup).DeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
		{
			name: "ForceDeleteNodes rejects an unrelated node with a matching cloud provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", nodeNameTestProviderID)},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", nodeNameTestProviderID)},
				delete: (*nodeGroup).ForceDeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
		{
			name: "ForceDeleteNodes rejects an unrelated node with a placeholder machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", "requested://machine-1")},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", "requested://machine-1")},
				delete: (*nodeGroup).ForceDeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
		{
			name: "ForceDeleteNodes rejects an unrelated node with a bare machine-name provider ID",
			setup: setup{
				nodes:              []*apiv1.Node{newNode("fake-node", "machine-1")},
				machines:           []*v1alpha1.Machine{newMachine("machine-1", nodeNameTestProviderID, nil, "machinedeployment-1", "machineset-1", "", true)},
				machineSets:        newMachineSets(1, "machinedeployment-1"),
				machineDeployments: newMachineDeployments(1, 2, nil, nil, nil),
				nodeGroups:         []string{nodeGroup1},
				targetCoreFakeResourceActions: &customfake.ResourceActions{
					Node: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected node cordoning", 0)},
				},
				controlMachineFakeResourceActions: &customfake.ResourceActions{
					MachineDeployment: customfake.Actions{Update: customfake.CreateFakeResponse(1, "unexpected machine deletion request", 0)},
				},
			},
			action: action{
				nodes:  []*apiv1.Node{newNode("fake-node", "machine-1")},
				delete: (*nodeGroup).ForceDeleteNodes,
			},
			expect: expect{
				mdName:      "machinedeployment-1",
				mdReplicas:  2,
				machineName: "machine-1",
				err:         fmt.Errorf("fake-node belongs to a different MachineDeployment than %q", "machinedeployment-1"),
			},
		},
	}

	for _, entry := range table {
		entry := entry
		t.Run(entry.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			stop := make(chan struct{})
			defer close(stop)
			controlMachineObjects, targetCoreObjects, controlAppsObjects := setupEnv(&entry.setup)
			m, trackers, hasSyncedCacheFns := createMcmManager(t, stop, testNamespace, entry.setup.nodeGroups, controlMachineObjects, targetCoreObjects, controlAppsObjects)
			defer trackers.Stop()
			waitForCacheSync(t, stop, hasSyncedCacheFns)

			trackers.TargetCore.SetFailAtFakeResourceActions(entry.setup.targetCoreFakeResourceActions)
			trackers.ControlMachine.SetFailAtFakeResourceActions(entry.setup.controlMachineFakeResourceActions)
			group, err := buildNodeGroupFromSpec(entry.setup.nodeGroups[0], m)
			g.Expect(err).ToNot(HaveOccurred())

			err = entry.action.delete(group, entry.action.nodes)
			g.Expect(err).To(Equal(entry.expect.err))
			// Unconsumed fake responses prove no deletion or cordoning update was attempted.
			g.Expect(entry.setup.controlMachineFakeResourceActions.MachineDeployment.Update.IsFakingEnabled()).To(BeTrue())
			g.Expect(entry.setup.targetCoreFakeResourceActions.Node.Update.IsFakingEnabled()).To(BeTrue())

			deployment, err := m.machineClient.MachineDeployments(m.namespace).Get(context.Background(), entry.expect.mdName, metav1.GetOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(deployment.Spec.Replicas).To(Equal(entry.expect.mdReplicas))
			g.Expect(deployment.Annotations).ToNot(HaveKey(machineutils.TriggerDeletionByMCM))
			machine, err := m.machineClient.Machines(m.namespace).Get(context.Background(), entry.expect.machineName, metav1.GetOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(machine.DeletionTimestamp).To(BeNil())
			node, err := m.nodeInterface.Get(context.Background(), entry.action.nodes[0].Name, metav1.GetOptions{})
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
