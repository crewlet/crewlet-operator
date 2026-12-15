package controller

import (
	"context"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The StorageClass the homes tests keep homes on, another, the provisioner
// of the classes they make, and a data claim's size.
const (
	homesClass      = "homes"
	testProvisioner = "example.com/disks"
	otherClass      = "other"
	homesTestClaim  = "data-orbit-data-0"
	homesTestHome   = "home-box-0123456789ab"
	homesTestGrown  = "1Ti"
	homesTestSmall  = "16Gi"
	homesQuotaClass = homesClass + storageClassClaims
)

// storageClass is the homes' StorageClass of binding mode and reclaim
// policy, the cluster's default where isDefault.
func storageClass(mode storagev1.VolumeBindingMode, reclaim corev1.PersistentVolumeReclaimPolicy,
	isDefault bool,
) *storagev1.StorageClass {
	sc := &storagev1.StorageClass{
		Name: homesClass, Provisioner: testProvisioner, VolumeBindingMode: &mode, ReclaimPolicy: &reclaim,
	}
	if isDefault {
		sc.Annotations = map[string]string{isDefaultClassAnnotation: defaultClassMarked}
	}
	return sc
}

// testClaim is a claim of class asking for size in the box pods tests'
// namespace, labelled labels.
func testClaim(name, class, size string, labels map[string]string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		Namespace: boxPodsTestNamespace, Name: name, UID: types.UID("uid-" + name), Labels: labels,
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: new(class),
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)},
			},
		},
	}
}

// TestAHomesClassMustBindAtItsFirstPodAndDeleteWhatItReleases: the homes'
// StorageClass fits only where it binds a claim at its first pod and deletes
// a released claim's volume, and each misfit names which.
//
// Mutation: let a class that binds a claim at once through, or one that
// keeps released volumes, and its case fits.
func TestAHomesClassMustBindAtItsFirstPodAndDeleteWhatItReleases(t *testing.T) {
	t.Parallel()
	wait, now := storagev1.VolumeBindingWaitForFirstConsumer, storagev1.VolumeBindingImmediate
	del, keep := corev1.PersistentVolumeReclaimDelete, corev1.PersistentVolumeReclaimRetain
	for _, tc := range []struct {
		name string
		sc   *storagev1.StorageClass
		want string
	}{
		{"bound at its first pod and deleting", storageClass(wait, del, false),
			crewletaiv1alpha1.ReasonStorageClassFits},
		{"bound when made", storageClass(now, del, false), crewletaiv1alpha1.ReasonStorageClassBindsEarly},
		{"no binding mode", &storagev1.StorageClass{Name: homesClass, ReclaimPolicy: &del},
			crewletaiv1alpha1.ReasonStorageClassBindsEarly},
		{"keeping released volumes", storageClass(wait, keep, false),
			crewletaiv1alpha1.ReasonStorageClassKeepsVolumes},
		{"no reclaim policy", &storagev1.StorageClass{Name: homesClass, VolumeBindingMode: &wait},
			crewletaiv1alpha1.ReasonStorageClassKeepsVolumes},
	} {
		if reason, message := judgeHomesClass(tc.sc); reason != tc.want {
			t.Errorf("a class %s is judged %s (%s), want %s", tc.name, reason, message, tc.want)
		}
	}
}

// TestADataClaimNeverMeetsTheHomesBound: the homes' quota counts claims of
// the homes' class, quota.pods for the homes and one for every other claim of
// it, whatever that claim asks for, and bounds no bytes: a data volume of the
// class that grows leaves the homes' room as it was and is never refused by
// it, and a data claim the StatefulSet is about to make is counted once,
// before and after it exists.
//
// Mutation: count the other claims by their bytes, bound requests.storage,
// count a home as another claim, or count a coming claim that exists twice,
// and this fails.
func TestADataClaimNeverMeetsTheHomesBound(t *testing.T) {
	t.Parallel()
	home := testClaim(homesTestHome, homesClass, "10Gi", boxHomeLabels)
	data := testClaim(homesTestClaim, homesClass, homesTestSmall, map[string]string{managedByLabel: FieldOwner})
	elsewhere := testClaim("scratch", otherClass, homesTestSmall, nil)
	beta := testClaim("legacy", otherClass, homesTestSmall, nil)
	beta.Annotations = map[string]string{betaClassAnnotation: homesClass}
	claims := []corev1.PersistentVolumeClaim{*home, *data, *elsewhere, *beta}
	slots := func(claims []corev1.PersistentVolumeClaim, coming ...string) int64 {
		quota := boxHomesQuotaObject(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany},
			&boxHomes{class: homesClass, slots: 8 + otherClaims(claims, homesClass, coming)})
		if len(*quota.Spec.Hard) != 1 {
			t.Fatalf("the homes' quota bounds %v, want the class's claims alone", *quota.Spec.Hard)
		}
		if len(quota.Spec.Scopes) > 0 || quota.Spec.ScopeSelector != nil {
			t.Fatalf("the homes' quota is scoped (%v, %v): a scope selects pods alone", quota.Spec.Scopes, quota.Spec.ScopeSelector)
		}
		count := (*quota.Spec.Hard)[corev1.ResourceName(homesQuotaClass)]
		return count.Value()
	}
	if got := slots(claims); got != 10 {
		t.Errorf("the homes' quota admits %d claims of the class, want 8 homes beside the data and legacy claims", got)
	}
	grown := slices.Clone(claims)
	grown[1] = *testClaim(homesTestClaim, homesClass, homesTestGrown, data.Labels)
	if got := slots(grown); got != 10 {
		t.Errorf("a data claim grown to %s leaves the homes' quota at %d claims, want 10", homesTestGrown, got)
	}
	if got := slots(claims[2:3], homesTestClaim); got != 9 {
		t.Errorf("a data claim about to be made leaves the homes' quota at %d claims, want 9", got)
	}
	if got := slots(claims, homesTestClaim); got != 10 {
		t.Errorf("a coming data claim that exists is counted again: %d claims, want 10", got)
	}
}

// homesReconciler is a reconciler over a fake cluster holding objects, whose
// API reader fails a StorageClass read with readErr where it is set.
func homesReconciler(readErr error, objects ...client.Object) (*CompanyReconciler, client.Client) {
	cluster := fakeClient().WithObjects(objects...).Build()
	var reader client.Reader = cluster
	if readErr != nil {
		reader = interceptor.NewClient(cluster, interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object,
				opts ...client.GetOption,
			) error {
				if _, ok := obj.(*storagev1.StorageClass); ok {
					return readErr
				}
				return c.Get(ctx, key, obj, opts...)
			},
		})
	}
	return &CompanyReconciler{Client: cluster, APIReader: reader, Clock: func() time.Time { return boxPodsTestNow }},
		cluster
}

// TestTheHomesAreKeptOnAClassThatFitsAlone: keepBoxHomes reports
// BoxHomesKept from the homes' StorageClass as read, True only where it fits,
// and counts the claims the homes' quota admits: quota.pods, every other
// claim of the class, and the data claims the StatefulSet is about to make
// where its template names the class, or names none while the class is the
// cluster's default. A class without homes reports none.
//
// Mutation: report a missing or unreadable class as fit, count the data
// claims of another class, or keep the condition once the class drops
// homes, and this fails.
func TestTheHomesAreKeptOnAClassThatFitsAlone(t *testing.T) {
	t.Parallel()
	wait, del := storagev1.VolumeBindingWaitForFirstConsumer, corev1.PersistentVolumeReclaimDelete
	forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "storage.k8s.io", Resource: "storageclasses"},
		homesClass, nil)
	withHomes := func(dataClass string) *crewletaiv1alpha1.EngineClass {
		class := boxPodsClass()
		class.Spec.BoxPods.Homes = crewletaiv1alpha1.BoxHomes{StorageClassName: homesClass}
		class.Spec.Data.Storage.StorageClassName = dataClass
		return class
	}
	for _, tc := range []struct {
		name      string
		class     *crewletaiv1alpha1.EngineClass
		objects   []client.Object
		readErr   error
		reason    string
		slots     int64
		keepsNone bool
	}{
		{name: "a fitting class", class: withHomes(otherClass),
			objects: []client.Object{storageClass(wait, del, false)},
			reason:  crewletaiv1alpha1.ReasonStorageClassFits, slots: 8},
		{name: "a missing class", class: withHomes(otherClass),
			reason: crewletaiv1alpha1.ReasonStorageClassNotFound, slots: 8},
		{name: "an unreadable class", class: withHomes(otherClass), readErr: forbidden,
			reason: crewletaiv1alpha1.ReasonStorageClassUnread, slots: 8},
		{name: "data volumes of the class", class: withHomes(homesClass),
			objects: []client.Object{storageClass(wait, del, false)},
			reason:  crewletaiv1alpha1.ReasonStorageClassFits, slots: 9},
		{name: "data volumes of the default class, which it is", class: withHomes(""),
			objects: []client.Object{storageClass(wait, del, true)},
			reason:  crewletaiv1alpha1.ReasonStorageClassFits, slots: 9},
		{name: "data volumes of the default class, which it is not", class: withHomes(""),
			objects: []client.Object{storageClass(wait, del, false)},
			reason:  crewletaiv1alpha1.ReasonStorageClassFits, slots: 8},
		{name: "data volumes of the class, one made", class: withHomes(homesClass),
			objects: []client.Object{storageClass(wait, del, false),
				testClaim(homesTestClaim, homesClass, homesTestSmall, nil)},
			reason: crewletaiv1alpha1.ReasonStorageClassFits, slots: 9},
		{name: "no homes", class: boxPodsClass(), keepsNone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany,
				Spec: crewletaiv1alpha1.CompanySpec{Topology: crewletaiv1alpha1.CompanyTopology{
					Data: crewletaiv1alpha1.DataTopology{Replicas: 1}}}}
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
				Type: crewletaiv1alpha1.ConditionBoxHomesKept, Status: metav1.ConditionTrue, Reason: "Earlier"})
			r, _ := homesReconciler(tc.readErr, tc.objects...)
			homes, err := r.keepBoxHomes(context.Background(), c, tc.class)
			if err != nil {
				t.Fatal(err)
			}
			condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept)
			if tc.keepsNone {
				if homes != nil || condition != nil {
					t.Errorf("a class without homes keeps %+v and reports %+v", homes, condition)
				}
				return
			}
			fits := tc.reason == crewletaiv1alpha1.ReasonStorageClassFits
			switch {
			case condition == nil:
				t.Fatal("no BoxHomesKept")
			case condition.Reason != tc.reason || (condition.Status == metav1.ConditionTrue) != fits:
				t.Errorf("BoxHomesKept is %s %s (%s), want reason %s", condition.Status, condition.Reason,
					condition.Message, tc.reason)
			}
			if homes.keeps() != fits || homes.slots != tc.slots || homes.class != homesClass {
				t.Errorf("the homes are %+v, want class %s keeping %v with %d claims", homes, homesClass, fits, tc.slots)
			}
			shape := render.BoxShape(tc.class, serviceAccountName(c), homes.keeps())
			if (shape[render.BoxShapeHomeClass] == homesClass) != fits {
				t.Errorf("the box shape names the homes' class as %q although the class fits = %v",
					shape[render.BoxShapeHomeClass], fits)
			}
		})
	}
}

// TestHomesAreLetGoWhereTheEngineKeepsNone: a sweep where the engine is not
// to keep homes deletes every home claim it made, by its labels, and none
// already deleting, and leaves every other claim; where it keeps homes, it
// deletes none. Dropping homes deletes their quota.
//
// Mutation: let go of homes the engine keeps, or of a data claim, and this
// fails.
func TestHomesAreLetGoWhereTheEngineKeepsNone(t *testing.T) {
	t.Parallel()
	deleting := testClaim("home-box-0123456789ac", homesClass, "10Gi", boxHomeLabels)
	deleting.DeletionTimestamp = &metav1.Time{Time: boxPodsTestNow}
	deleting.Finalizers = []string{"kubernetes.io/pvc-protection"}
	objects := func() []client.Object {
		return []client.Object{
			testClaim(homesTestHome, homesClass, "10Gi", boxHomeLabels), deleting.DeepCopy(),
			testClaim(homesTestClaim, homesClass, homesTestSmall, map[string]string{managedByLabel: FieldOwner}),
			testClaim("not-a-home", homesClass, "10Gi", map[string]string{managedByLabel: "someone-else",
				componentLabel: boxHomeComponent}),
		}
	}
	for _, keeps := range []bool{true, false} {
		r, cluster := homesReconciler(nil, objects()...)
		if err := r.sweepBoxPods(context.Background(), boxPodsTestNamespace, keeps); err != nil {
			t.Fatal(err)
		}
		left := &corev1.PersistentVolumeClaimList{}
		if err := cluster.List(context.Background(), left, client.InNamespace(boxPodsTestNamespace)); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(left.Items))
		for i := range left.Items {
			names = append(names, left.Items[i].Name)
		}
		slices.Sort(names)
		want := []string{homesTestClaim, homesTestHome, deleting.Name, "not-a-home"}
		if !keeps {
			want = []string{homesTestClaim, deleting.Name, "not-a-home"}
		}
		if !slices.Equal(names, want) {
			t.Errorf("a sweep keeping homes = %v leaves the claims %v, want %v", keeps, names, want)
		}
	}

	c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany, UID: "uid-company"}
	owner := ownerReference(c)
	quota := &corev1.ResourceQuota{Namespace: boxPodsTestNamespace, Name: boxHomesQuotaName,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: *owner.APIVersion, Kind: *owner.Kind,
			Name: c.Name, UID: c.UID, Controller: owner.Controller}}}
	r, cluster := homesReconciler(nil, quota)
	if _, err := r.keepBoxHomes(context.Background(), c, boxPodsClass()); err != nil {
		t.Fatal(err)
	}
	err := cluster.Get(context.Background(), client.ObjectKeyFromObject(quota), &corev1.ResourceQuota{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("the homes' quota outlives the class's homes: %v", err)
	}
}
