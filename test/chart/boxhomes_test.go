package chart_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// What the box pods policy says of each rule it holds a box home's claim to.
const (
	ruleHomeShape  = "is a box home's: named home-box- and 12 hexadecimal digits"
	ruleHomeClass  = "a box home's claim is made in the class's homes' StorageClass"
	ruleNoHomes    = "the class keeps no box homes"
	ruleHomeSize   = "a box home's claim is ReadWriteOnce and asks for at most the class's homes' size"
	ruleHomeVolume = "a box home's claim names no volume, selector, dataSource or dataSourceRef"
	ruleHomeOwner  = "a box home's claim is made with no owner"
	ruleHomeOthers = "a company's engine changes box homes' claims alone"
	ruleHomeSpec   = "a company's engine changes neither the spec nor the finalizers of a box home's claim"
	ruleHomeLabels = "a company's engine changes a box home's labels and annotations under crewlet.ai/ alone"
	ruleHomeOwners = "a box home's claim is owned by no one, or by one box pod alone"
	ruleHomeDelete = "a company's engine deletes box homes' claims alone"
)

// The homes' StorageClass and size of the specs' class, a home claim's name,
// the finalizer Kubernetes protects a claim in use with, and the annotation
// that names a box pod's home claim.
const (
	homesStorage   = "encrypted-homes"
	homesSize      = "20Gi"
	homeClaimName  = "home-" + boxName
	pvcProtection  = "kubernetes.io/pvc-protection"
	boxClaimMarker = "crewlet.ai/box-claim"
)

// The component labels of a home claim and of the Company's data, the
// volume a box pod mounts its home as, an owner's kind, and a case's name.
const (
	homeComponent  = "home"
	dataComponent  = "data"
	homeVolume     = "home"
	kindPod        = "Pod"
	caseUnlabelled = "unlabelled"
)

// homeLabels are the labels the engine gives a home claim.
var homeLabels = map[string]string{labelManagedBy: boxManagedBy, labelComponent: homeComponent}

// homesClass is boxClass whose boxPods keep homes on homesStorage of
// homesSize.
func homesClass(runtimeClass string) *crewletv1alpha1.EngineClass {
	class := boxClass(runtimeClass)
	class.Spec.BoxPods.Homes = crewletv1alpha1.BoxHomes{
		StorageClassName: homesStorage, Size: new(resource.MustParse(homesSize)),
	}
	return class
}

// engineClaim is a box home's claim as the engine makes one, field for field
// as crewlet's internal/sandbox/kube_kept.go, (*KubeBoxes).homeClaim, writes
// it: named home- and its first box's name,
// labelled as a home of the fleet, of the homes' class and size,
// ReadWriteOnce; mutate makes it what a subverted engine would ask for.
func engineClaim(ns, name string, mutate ...func(*corev1.PersistentVolumeClaim)) *corev1.PersistentVolumeClaim {
	labels := maps.Clone(homeLabels)
	maps.Copy(labels, map[string]string{"crewlet.ai/box-fleet": "5d41402abc4b2a76b9719d911017c592",
		"crewlet.ai/kept": "running", "crewlet.ai/kept-box": strings.TrimPrefix(name, "home-")})
	c := &corev1.PersistentVolumeClaim{
		Namespace: ns, Name: name, Labels: labels,
		Annotations: map[string]string{"crewlet.ai/kept-setup": "setup-1", "crewlet.ai/kept-activated": "1765800000"},
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: new(homesStorage),
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(homesSize)},
			},
		},
	}
	for _, m := range mutate {
		m(c)
	}
	return c
}

// homePod is the engine's box pod for class mounting claim as its home, as
// (*KubeBoxes).pod writes one with a home claim.
func homePod(ns, name string, class *crewletv1alpha1.EngineClass, claim string,
	mutate ...func(*corev1.Pod),
) *corev1.Pod {
	return enginePod(ns, name, class, append([]func(*corev1.Pod){func(p *corev1.Pod) {
		p.Annotations[boxClaimMarker] = claim
		for i := range p.Spec.Volumes {
			if p.Spec.Volumes[i].Name == homeVolume {
				p.Spec.Volumes[i].VolumeSource = corev1.VolumeSource{
					PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim},
				}
			}
		}
	}}, mutate...)...)
}

// awaitClaimRule creates, as the engine, claims of fresh home names made by
// claimOf until the box pods policy refuses one with want: the API server
// learns of the policy's parameters in the background. A claim admitted
// meanwhile stays, Terminating at most, since no controller here removes the
// pvc-protection finalizer, so each attempt takes a name of its own.
func awaitClaimRule(t *testing.T, engine client.Client, claimOf func(name string) *corev1.PersistentVolumeClaim,
	want string,
) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for i := 0; ; i++ {
		err := engine.Create(ctx, claimOf(fmt.Sprintf("home-box-ffff%08x", i)))
		if err != nil && strings.Contains(err.Error(), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the box pods policy never refused a claim with %q; last answer: %v", want, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestTheEnginesClaimsAreBoxHomes binds the box engine role to a company's
// engine as the operator does and acts as the engine: the home claim it
// makes is admitted, and a claim that differs from it by one thing the home's
// shape fixes is refused, as the engine or as the cluster's administrator,
// each with the rule it breaks. It may change its homes' crewlet.ai/ labels
// and annotations and their owner, as its keep and take do, and nothing else
// of a home or anything of another claim, while the volume controllers, for
// which the administrator stands in, are held to none of it; it may
// delete its homes alone, each judged by its name and labels both; and its
// box pod may mount the home its annotation names, and no other claim.
//
// Mutation: drop any one of the claim rules, hold every claim's update to the
// engine's rule, or let the engine's change through on a claim that is not a
// home, and its case is admitted.
func TestTheEnginesClaimsAreBoxHomes(t *testing.T) {
	ns := namespace(t, "bh-"+tenantName, nil).Name
	runtimeClass(t, "bh-gvisor")
	class := homesClass("bh-gvisor")
	boxShapeIn(t, as(t, managerUser), ns, class)
	engine := bindBoxEngine(t, ns)
	awaitClaimRule(t, engine, func(name string) *corev1.PersistentVolumeClaim {
		return engineClaim(ns, name, func(c *corev1.PersistentVolumeClaim) { c.Spec.StorageClassName = new("other") })
	}, ruleHomeClass)

	home := engineClaim(ns, homeClaimName)
	expect(t, engine.Create(ctx, home), "")
	t.Run("protects the engine's home as Kubernetes does every claim, and no more", func(t *testing.T) {
		if !slices.Equal(home.Finalizers, []string{pvcProtection}) {
			t.Errorf("the home claim's finalizers are %v, want %s alone, which the policy requires", home.Finalizers,
				pvcProtection)
		}
	})
	for name, c := range map[string]struct {
		mutate func(*corev1.PersistentVolumeClaim)
		want   string
	}{
		caseAnotherName: {func(c *corev1.PersistentVolumeClaim) { c.Name = "data-acme-data-0" }, ruleHomeShape},
		caseUnlabelled:  {func(c *corev1.PersistentVolumeClaim) { c.Labels = nil }, ruleHomeShape},
		"of another class": {func(c *corev1.PersistentVolumeClaim) {
			c.Spec.StorageClassName = new("standard")
		}, ruleHomeClass},
		"of no class": {func(c *corev1.PersistentVolumeClaim) { c.Spec.StorageClassName = nil }, ruleHomeClass},
		"shared by nodes": {func(c *corev1.PersistentVolumeClaim) {
			c.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
		}, ruleHomeSize},
		"larger than a home": {func(c *corev1.PersistentVolumeClaim) {
			c.Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("21Gi")
		}, ruleHomeSize},
		"on a volume it names": {func(c *corev1.PersistentVolumeClaim) { c.Spec.VolumeName = "pv-data" }, ruleHomeVolume},
		"on a volume it selects": {func(c *corev1.PersistentVolumeClaim) {
			c.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"volume": dataComponent}}
		}, ruleHomeVolume},
		"copied from another claim": {func(c *corev1.PersistentVolumeClaim) {
			c.Spec.DataSource = &corev1.TypedLocalObjectReference{Kind: "PersistentVolumeClaim", Name: "data-acme-data-0"}
		}, ruleHomeVolume},
		"owned by a pod": {func(c *corev1.PersistentVolumeClaim) {
			c.OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: kindPod, Name: boxName, UID: "uid-box"}}
		}, ruleHomeOwner},
		"with a finalizer of its own": {func(c *corev1.PersistentVolumeClaim) {
			c.Finalizers = []string{"example.com/hold"}
		}, ruleHomeOwner},
	} {
		t.Run("refuses the engine a claim "+name, func(t *testing.T) {
			expect(t, engine.Create(ctx, engineClaim(ns, otherHomeName(), c.mutate)), c.want)
		})
	}
	t.Run("holds the administrator's claim of a home's name to a home's", func(t *testing.T) {
		expect(t, admin.Create(ctx, engineClaim(ns, otherHomeName(), func(c *corev1.PersistentVolumeClaim) {
			c.Spec.StorageClassName = new("standard")
		})), ruleHomeClass)
	})
	data := engineClaim(ns, "data-acme-data-0", func(c *corev1.PersistentVolumeClaim) {
		c.Labels = map[string]string{labelManagedBy: "crewlet-operator", labelComponent: dataComponent}
		c.Spec.StorageClassName = new("standard")
	})
	t.Run("leaves the administrator's other claims alone", func(t *testing.T) {
		expect(t, admin.Create(ctx, data), "")
	})

	// update writes change over the home as read now, as writer.
	update := func(writer client.Client, name string, change func(*corev1.PersistentVolumeClaim)) error {
		got := &corev1.PersistentVolumeClaim{}
		if err := admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, got); err != nil {
			t.Fatal(err)
		}
		change(got)
		return writer.Update(ctx, got)
	}
	podOwner := metav1.OwnerReference{APIVersion: "v1", Kind: kindPod, Name: boxName, UID: "uid-box"}
	t.Run("lets the engine give its home to its box pod and record its keep", func(t *testing.T) {
		expect(t, update(engine, homeClaimName, func(c *corev1.PersistentVolumeClaim) {
			c.OwnerReferences = []metav1.OwnerReference{podOwner}
			c.Labels["crewlet.ai/kept-box"] = otherBoxName
		}), "")
		expect(t, update(engine, homeClaimName, func(c *corev1.PersistentVolumeClaim) {
			c.OwnerReferences = nil
			c.Labels["crewlet.ai/kept"] = "waiting"
			c.Annotations["crewlet.ai/kept-record"] = `{"turn":"turn-1"}`
		}), "")
	})
	for name, c := range map[string]struct {
		change func(*corev1.PersistentVolumeClaim)
		want   string
	}{
		"its volume": {func(c *corev1.PersistentVolumeClaim) { c.Spec.VolumeName = "pv-data" }, ruleHomeSpec},
		"a finalizer": {func(c *corev1.PersistentVolumeClaim) {
			c.Finalizers = append(c.Finalizers, "example.com/hold")
		}, ruleHomeSpec},
		"a label of another's": {func(c *corev1.PersistentVolumeClaim) {
			c.Labels[labelComponent] = dataComponent
		}, ruleHomeLabels},
		"an annotation of another's": {func(c *corev1.PersistentVolumeClaim) {
			c.Annotations["volume.kubernetes.io/selected-node"] = "node-b"
		}, ruleHomeLabels},
		"its owner, as a controller": {func(c *corev1.PersistentVolumeClaim) {
			owner := podOwner
			owner.Controller = new(true)
			c.OwnerReferences = []metav1.OwnerReference{owner}
		}, ruleHomeOwners},
		"its owner, blocking its deletion": {func(c *corev1.PersistentVolumeClaim) {
			owner := podOwner
			owner.BlockOwnerDeletion = new(true)
			c.OwnerReferences = []metav1.OwnerReference{owner}
		}, ruleHomeOwners},
		"two owners": {func(c *corev1.PersistentVolumeClaim) {
			second := podOwner
			second.Name, second.UID = otherBoxName, "uid-other-box"
			c.OwnerReferences = []metav1.OwnerReference{podOwner, second}
		}, ruleHomeOwners},
		"an owner that is no box pod": {func(c *corev1.PersistentVolumeClaim) {
			c.OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: kindPod, Name: "acme-data-0",
				UID: "uid-data"}}
		}, ruleHomeOwners},
	} {
		t.Run("refuses the engine a change of its home's "+name, func(t *testing.T) {
			expect(t, update(engine, homeClaimName, c.change), c.want)
		})
	}
	t.Run("refuses the engine a change of a claim that is no home", func(t *testing.T) {
		expect(t, update(engine, data.Name, func(c *corev1.PersistentVolumeClaim) {
			c.OwnerReferences = []metav1.OwnerReference{podOwner}
		}), ruleHomeOthers)
	})
	// Admission holds a home's name and labels together only as a claim is
	// made: an administrator may change either later, and the engine's
	// change is then judged by both.
	for name, c := range map[string]struct {
		claim  *corev1.PersistentVolumeClaim
		change func(*corev1.PersistentVolumeClaim)
	}{
		"labelled a home and not named one": {
			engineClaim(ns, "scratch", func(c *corev1.PersistentVolumeClaim) {
				c.Labels = nil
				c.Spec.StorageClassName = new("standard")
			}),
			func(c *corev1.PersistentVolumeClaim) { c.Labels = maps.Clone(homeLabels) },
		},
		"named a home and no longer labelled one": {
			engineClaim(ns, otherHomeName()),
			func(c *corev1.PersistentVolumeClaim) { c.Labels = nil },
		},
	} {
		t.Run("refuses the engine a change of a claim "+name, func(t *testing.T) {
			expect(t, admin.Create(ctx, c.claim), "")
			expect(t, update(admin, c.claim.Name, c.change), "")
			expect(t, update(engine, c.claim.Name, func(c *corev1.PersistentVolumeClaim) {
				c.OwnerReferences = []metav1.OwnerReference{podOwner}
			}), ruleHomeOthers)
		})
	}
	t.Run("holds the volume controllers to none of it", func(t *testing.T) {
		expect(t, update(admin, homeClaimName, func(c *corev1.PersistentVolumeClaim) {
			c.Annotations["volume.kubernetes.io/selected-node"] = "node-b"
			c.Spec.VolumeName = "pv-home"
		}), "")
	})

	t.Run("lets the engine's box pod mount the home it names", func(t *testing.T) {
		awaitDisk(t, engine, homePod(ns, boxName, class, homeClaimName))
	})
	for name, mutate := range map[string]func(*corev1.Pod){
		"another claim than it names": func(p *corev1.Pod) { p.Annotations[boxClaimMarker] = otherHomeName() },
		"a claim that is no home": func(p *corev1.Pod) {
			p.Annotations[boxClaimMarker] = data.Name
			p.Spec.Volumes[slices.IndexFunc(p.Spec.Volumes, func(v corev1.Volume) bool { return v.Name == homeVolume })].
				PersistentVolumeClaim.ClaimName = data.Name
		},
		"a home as another volume": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "work",
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: homeClaimName}})
		},
	} {
		t.Run("refuses the engine a box pod that mounts "+name, func(t *testing.T) {
			expect(t, engine.Create(ctx, homePod(ns, otherBoxName, class, homeClaimName, mutate)), ruleVolumes)
		})
	}

	t.Run("refuses the engine the delete of a claim that is no home", func(t *testing.T) {
		expect(t, engine.Delete(ctx, data), ruleHomeDelete)
	})
	t.Run("lets the engine delete its home", func(t *testing.T) {
		expect(t, engine.Delete(ctx, home), "")
	})
}

// TestNoHomeIsMadeWhereTheClassKeepsNone: where the box shape names no homes'
// class, because the class keeps none or its StorageClass does not fit, the
// engine's home claim is refused, though RBAC grants it the create.
//
// Mutation: compare the claim's class with the shape's without requiring
// one, and a claim of no class is admitted.
func TestNoHomeIsMadeWhereTheClassKeepsNone(t *testing.T) {
	ns := namespace(t, "bn-homes-"+tenantName, nil).Name
	runtimeClass(t, "bnh-gvisor")
	boxShapeIn(t, as(t, managerUser), ns, boxClass("bnh-gvisor"))
	engine := bindBoxEngine(t, ns)
	awaitClaimRule(t, engine, func(name string) *corev1.PersistentVolumeClaim {
		return engineClaim(ns, name, func(c *corev1.PersistentVolumeClaim) { c.Spec.StorageClassName = new("") })
	}, ruleNoHomes)
	expect(t, engine.Create(ctx, engineClaim(ns, homeClaimName)), ruleNoHomes)
}

// otherHome counts the home names otherHomeName gives.
var otherHome int

// otherHomeName is a home claim's name no spec has used: a claim admitted
// by mistake stays, Terminating at most, with no controller here to release
// it.
func otherHomeName() string {
	otherHome++
	return fmt.Sprintf("home-box-eeee%08x", otherHome)
}
