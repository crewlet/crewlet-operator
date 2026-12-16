package controller

import (
	"context"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A class's boxPods.homes has the company's engine keep each conversation's
// box home on a PersistentVolumeClaim of the homes' StorageClass in the
// Company's namespace, which the conversation's next turn takes into a new
// box pod on any node (ADR-0019; docs/reference/box-pods.md, "Kept homes"). The
// operator reads the StorageClass every reconcile and names it in the
// company's document only while it binds a claim at its first pod and deletes
// a released claim's volume (BoxHomesKept): the engine, which may not read
// StorageClasses, keeps homes on whatever class it is told. It bounds the
// homes with the ResourceQuota boxHomesQuotaName, writes the class and size
// into the box shape, by which the box pods policy holds every claim the
// engine creates, and deletes the homes once the engine is not to keep them.
const (
	// boxHomesQuotaName is the homes' ResourceQuota: unscoped, since a
	// ResourceQuota scope selects pods alone, and bounding the homes'
	// StorageClass's claims by count alone.
	boxHomesQuotaName = "crewlet-box-homes"

	// boxHomeComponent is the component label the engine gives a home claim.
	boxHomeComponent = "home"

	// storageClassClaims is the suffix of a quota's count of one
	// StorageClass's claims, after the class's name.
	storageClassClaims = ".storageclass.storage.k8s.io/persistentvolumeclaims"

	// isDefaultClassAnnotation marks the cluster's default StorageClass,
	// which a claim naming no class is given as it is admitted.
	isDefaultClassAnnotation = "storageclass.kubernetes.io/is-default-class"

	// defaultClassMarked is isDefaultClassAnnotation's value on the default.
	defaultClassMarked = "true"

	// betaClassAnnotation is the claim annotation that names a class before
	// spec.storageClassName, as the quota reads a claim's class.
	betaClassAnnotation = "volume.beta.kubernetes.io/storage-class"
)

// boxHomeLabels are the labels the engine gives a home claim, and
// boxHomeSelector selects them by.
var (
	boxHomeLabels   = map[string]string{managedByLabel: boxManagedBy, componentLabel: boxHomeComponent}
	boxHomeSelector = client.MatchingLabels(boxHomeLabels)
)

// boxHomes is what a reconcile found of a class's homes: their StorageClass,
// whether it fits, and how many claims of it the homes' quota admits.
type boxHomes struct {
	class string
	fits  bool
	slots int64
}

// keeps reports whether the engine is to keep its conversations' homes.
func (h *boxHomes) keeps() bool { return h != nil && h.fits }

// judgeHomesClass is the BoxHomesKept reason and message for the homes'
// StorageClass as read: it must bind a claim at its first pod, or a home's
// volume could be made on a node its box cannot run on, and delete a
// released claim's volume, or every home let go would keep its disk. Crewlet
// judges a class it may read alike (its classFits), and a StorageClass's
// binding mode and reclaim policy cannot change once it is made.
func judgeHomesClass(sc *storagev1.StorageClass) (reason, message string) {
	switch {
	case sc.VolumeBindingMode == nil || *sc.VolumeBindingMode != storagev1.VolumeBindingWaitForFirstConsumer:
		return crewletaiv1alpha1.ReasonStorageClassBindsEarly, fmt.Sprintf("StorageClass %s binds a claim when it is "+
			"made, so a home's volume could be made where its box cannot run: name a class with volumeBindingMode "+
			"WaitForFirstConsumer in the class's boxPods.homes.storageClassName. No box home is kept.", sc.Name)
	case sc.ReclaimPolicy == nil || *sc.ReclaimPolicy != corev1.PersistentVolumeReclaimDelete:
		return crewletaiv1alpha1.ReasonStorageClassKeepsVolumes, fmt.Sprintf("StorageClass %s keeps a released "+
			"claim's volume, so every home let go would keep its disk: name a class with reclaimPolicy Delete in the "+
			"class's boxPods.homes.storageClassName. No box home is kept.", sc.Name)
	}
	return crewletaiv1alpha1.ReasonStorageClassFits, fmt.Sprintf("The company's engine keeps each conversation's box "+
		"home on a claim of StorageClass %s, which binds at its first pod and deletes what it releases.", sc.Name)
}

// keepBoxHomes reads the class's homes' StorageClass and the claims of it in
// the Company's namespace, records BoxHomesKept, and returns what it found,
// nil where the class keeps no homes, whose quota it then removes. A
// StorageClass that is missing or that the operator may not read keeps no
// home, as one that does not fit.
func (r *CompanyReconciler) keepBoxHomes(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*boxHomes, error) {
	homes := class.Spec.BoxPods.Homes
	if !render.KeepsHomes(&class.Spec.BoxPods) {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept)
		return nil, r.dropControlled(ctx, c, quotaGVK, boxHomesQuotaName, r.deleteBoxObject(ctx, nil, true))
	}
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxHomesKept, Status: metav1.ConditionFalse, ObservedGeneration: c.Generation,
	}
	sc := &storagev1.StorageClass{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Name: homes.StorageClassName}, sc)
	switch {
	case apierrors.IsNotFound(err):
		condition.Reason = crewletaiv1alpha1.ReasonStorageClassNotFound
		condition.Message = fmt.Sprintf("StorageClass %s does not exist: create it, or name another in the class's "+
			"boxPods.homes.storageClassName. No box home is kept.", homes.StorageClassName)
	case apierrors.IsForbidden(err):
		condition.Reason = crewletaiv1alpha1.ReasonStorageClassUnread
		condition.Message = fmt.Sprintf("The operator may not read StorageClass %s: %s No box home is kept. %s",
			homes.StorageClassName, ended(err.Error()), boxPodsRights)
	case err != nil:
		return nil, fmt.Errorf("reading StorageClass %s: %w", homes.StorageClassName, err)
	default:
		condition.Reason, condition.Message = judgeHomesClass(sc)
	}
	if condition.Reason == crewletaiv1alpha1.ReasonStorageClassFits {
		condition.Status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&c.Status.Conditions, condition)

	claims := &corev1.PersistentVolumeClaimList{}
	if err := r.APIReader.List(ctx, claims, client.InNamespace(c.Namespace)); err != nil {
		return nil, fmt.Errorf("listing the PersistentVolumeClaims in %s: %w", c.Namespace, err)
	}
	coming, err := r.dataClaimsComing(ctx, c, class, homes.StorageClassName, sc.Annotations[isDefaultClassAnnotation] == defaultClassMarked)
	if err != nil {
		return nil, err
	}
	pods, _ := boxesPodBound(class)
	return &boxHomes{
		class: homes.StorageClassName,
		fits:  condition.Status == metav1.ConditionTrue,
		slots: pods + otherClaims(claims.Items, homes.StorageClassName, coming),
	}, nil
}

// dataClaimsComing names the data volume claims of the Company's StatefulSet
// that its pods ask for in the homes' StorageClass: those of its ordinals
// under the replicas it is about to be given, where its claim template names
// the class, or names none while the class is the cluster's default. The
// StatefulSet controller makes a missing one as soon as the StatefulSet is
// written, after the homes' quota, so the quota counts it before it exists.
func (r *CompanyReconciler) dataClaimsComing(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, homesClass string,
	isDefault bool,
) ([]string, error) {
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return nil, err
	}
	template := class.Spec.Data.Storage.StorageClassName
	if existing != nil {
		template = ""
		for i := range existing.Spec.VolumeClaimTemplates {
			if claim := &existing.Spec.VolumeClaimTemplates[i]; claim.Name == dataVolume && claim.Spec.StorageClassName != nil {
				template = *claim.Spec.StorageClassName
			}
		}
	}
	if template != homesClass && (template != "" || !isDefault) {
		return nil, nil
	}
	replicas := dataReplicas(c)
	names := make([]string, 0, replicas)
	for i := range replicas {
		names = append(names, dataVolume+"-"+dataStatefulSetName(c)+"-"+strconv.Itoa(int(i)))
	}
	return names, nil
}

// otherClaims counts the claims of class among claims that are not box
// homes, one each whatever it asks for, and each name of coming that is not
// among claims yet: the room the homes' quota leaves them beside the homes'
// own. Counting them rather than their bytes is what lets a data volume of
// the class grow without ever meeting the homes' bound (BoxHomes).
func otherClaims(claims []corev1.PersistentVolumeClaim, class string, coming []string) int64 {
	var n int64
	seen := make(map[string]bool, len(claims))
	for i := range claims {
		claim := &claims[i]
		seen[claim.Name] = true
		if claimClass(claim) == class && !isBoxHome(claim) {
			n++
		}
	}
	for _, name := range coming {
		if !seen[name] {
			n++
		}
	}
	return n
}

// claimClass is the StorageClass a quota counts claim in: its beta
// annotation's, else its spec's.
func claimClass(claim *corev1.PersistentVolumeClaim) string {
	if class, ok := claim.Annotations[betaClassAnnotation]; ok {
		return class
	}
	if claim.Spec.StorageClassName != nil {
		return *claim.Spec.StorageClassName
	}
	return ""
}

// isBoxHome reports whether claim carries the labels the engine gives a home.
func isBoxHome(claim client.Object) bool {
	labels := claim.GetLabels()
	return labels[managedByLabel] == boxManagedBy && labels[componentLabel] == boxHomeComponent
}

// boxHomesQuotaObject is the homes' ResourceQuota: homes.slots claims of the
// homes' StorageClass, and no bound on their bytes, which the box pods policy
// holds each home to.
func boxHomesQuotaObject(c *crewletaiv1alpha1.Company, homes *boxHomes) *corev1ac.ResourceQuotaApplyConfiguration {
	return corev1ac.ResourceQuota(boxHomesQuotaName, c.Namespace).
		WithLabels(labelsFor(c, componentBoxes)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(corev1ac.ResourceQuotaSpec().WithHard(corev1.ResourceList{
			corev1.ResourceName(homes.class + storageClassClaims): *resource.NewQuantity(homes.slots, resource.DecimalSI),
		}))
}

// releaseBoxHomes deletes, in the namespace, every home claim the engine
// made, by its UID: the engine is not to keep homes, and none would ever be
// taken or let go. A home a running box mounts stays until its pod is gone
// (kubernetes.io/pvc-protection).
func (r *CompanyReconciler) releaseBoxHomes(ctx context.Context, namespace string) error {
	claims := &metav1.PartialObjectMetadataList{}
	claims.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("PersistentVolumeClaimList"))
	if err := r.APIReader.List(ctx, claims, client.InNamespace(namespace), boxHomeSelector); err != nil {
		return fmt.Errorf("listing the box home claims in %s: %w", namespace, err)
	}
	for i := range claims.Items {
		claim := &claims.Items[i]
		if claim.DeletionTimestamp != nil {
			continue
		}
		claim.SetGroupVersionKind(claimGVK)
		uid := claim.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, claim, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting box home claim %s/%s: %w", namespace, claim.Name, err)
		}
	}
	return nil
}

// claimGVK is a PersistentVolumeClaim's kind.
var claimGVK = corev1.SchemeGroupVersion.WithKind("PersistentVolumeClaim")
