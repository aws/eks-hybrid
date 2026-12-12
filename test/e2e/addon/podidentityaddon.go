package addon

import (
	"context"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/util/wait"
	clientgo "k8s.io/client-go/kubernetes"

	"github.com/aws/eks-hybrid/test/e2e/errors"
	"github.com/aws/eks-hybrid/test/e2e/kubernetes"
)

type PodIdentityAddon struct {
	Addon
	roleArn string
}

const (
	podIdentityServiceAccount = "pod-identity-sa"
	podIdentityAgent          = "eks-pod-identity-agent"
	bucketObjectKey           = "test"
	bucketObjectContent       = "RANDOM-WORD"

	serviceAccountRetryInterval = 5 * time.Second
	serviceAccountRetryTimeout  = 2 * time.Minute
)

func NewPodIdentityAddon(cluster, roleArn string) PodIdentityAddon {
	return PodIdentityAddon{
		Addon: Addon{
			Cluster:       cluster,
			Name:          podIdentityAgent,
			Configuration: "{\"daemonsets\":{\"hybrid\":{\"create\": true},\"hybrid-bottlerocket\":{\"create\": true}}}",
		},
		roleArn: roleArn,
	}
}

func (p PodIdentityAddon) Create(ctx context.Context, logger logr.Logger, eksClient *eks.Client, k8sClient clientgo.Interface) error {
	if err := p.Addon.Create(ctx, eksClient, logger); err != nil {
		return err
	}

	// Provision PodIdentity addon related resources
	// Create service account in kubernetes with retry for DNS resolution issues.
	// The new cluster endpoint may not resolve right after ACTIVE, and a "no such host"
	// answer is cached for 60s, so the retry has to last longer than that.
	logger.Info("Creating service account with retry logic for DNS resolution", "serviceAccount", podIdentityServiceAccount)
	start := time.Now()
	var lastErr error
	err := wait.PollUntilContextTimeout(ctx, serviceAccountRetryInterval, serviceAccountRetryTimeout, true, func(ctx context.Context) (bool, error) {
		lastErr = kubernetes.NewServiceAccount(ctx, logger, k8sClient, defaultNamespace, podIdentityServiceAccount)
		if lastErr != nil {
			logger.Info("Creating service account failed, retrying", "serviceAccount", podIdentityServiceAccount, "error", lastErr)
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		// Return the last real error instead of the generic poll timeout.
		if lastErr != nil {
			return lastErr
		}
		return err
	}
	logger.Info("Created service account", "serviceAccount", podIdentityServiceAccount, "took", time.Since(start))

	createPodIdentityAssociationInput := &eks.CreatePodIdentityAssociationInput{
		ClusterName:    &p.Cluster,
		Namespace:      aws.String(defaultNamespace),
		RoleArn:        &p.roleArn,
		ServiceAccount: aws.String(podIdentityServiceAccount),
	}

	_, err = eksClient.CreatePodIdentityAssociation(ctx, createPodIdentityAssociationInput)
	if err == nil || errors.IsType(err, &types.ResourceInUseException{}) {
		return nil
	}

	return err
}

func (p PodIdentityAddon) UploadFileForVerification(ctx context.Context, logger logr.Logger, client *s3.Client, bucket string) error {
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(bucketObjectKey),
		Body:   strings.NewReader(bucketObjectContent),
	}); err != nil {
		return err
	}

	return nil
}
