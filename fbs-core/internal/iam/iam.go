// Package iam defines the access-control vocabulary shared by every layer:
// user roles and S3 data-plane actions. It imports no internal package, so
// auth, authz, metadata, and the HTTP handlers can all depend on it.
package iam

import "errors"

// Role is a user's system-wide role.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// ErrInvalidRole is returned when a value is not a known Role.
var ErrInvalidRole = errors.New("role must be admin or member")

// ParseRole converts a stored or requested value into a Role.
func ParseRole(value string) (Role, error) {
	switch role := Role(value); role {
	case RoleAdmin, RoleMember:
		return role, nil
	default:
		return "", ErrInvalidRole
	}
}

// Action is an S3 data-plane action name. Handlers map protocol operations
// to these names; grants and the evaluator speak only these names.
type Action string

const (
	ActionGetLifecycleConfiguration        Action = "s3:GetLifecycleConfiguration"
	ActionPutLifecycleConfiguration        Action = "s3:PutLifecycleConfiguration"
	ActionGetBucketVersioning              Action = "s3:GetBucketVersioning"
	ActionPutBucketVersioning              Action = "s3:PutBucketVersioning"
	ActionGetBucketTagging                 Action = "s3:GetBucketTagging"
	ActionPutBucketTagging                 Action = "s3:PutBucketTagging"
	ActionGetBucketObjectLockConfiguration Action = "s3:GetBucketObjectLockConfiguration"
	ActionPutBucketObjectLockConfiguration Action = "s3:PutBucketObjectLockConfiguration"
	ActionGetBucketPolicy                  Action = "s3:GetBucketPolicy"
	ActionPutBucketPolicy                  Action = "s3:PutBucketPolicy"
	ActionDeleteBucketPolicy               Action = "s3:DeleteBucketPolicy"
	ActionGetBucketPolicyStatus            Action = "s3:GetBucketPolicyStatus"
	ActionGetBucketPublicAccessBlock       Action = "s3:GetBucketPublicAccessBlock"
	ActionPutBucketPublicAccessBlock       Action = "s3:PutBucketPublicAccessBlock"
	ActionGetBucketOwnershipControls       Action = "s3:GetBucketOwnershipControls"
	ActionPutBucketOwnershipControls       Action = "s3:PutBucketOwnershipControls"
	ActionGetBucketAcl                     Action = "s3:GetBucketAcl"
	ActionPutBucketAcl                     Action = "s3:PutBucketAcl"
	ActionGetObjectAcl                     Action = "s3:GetObjectAcl"
	ActionPutObjectAcl                     Action = "s3:PutObjectAcl"
	ActionGetBucketCORS                    Action = "s3:GetBucketCORS"
	ActionPutBucketCORS                    Action = "s3:PutBucketCORS"
	ActionGetEncryptionConfiguration       Action = "s3:GetEncryptionConfiguration"
	ActionPutEncryptionConfiguration       Action = "s3:PutEncryptionConfiguration"
	ActionGetBucketNotification            Action = "s3:GetBucketNotification"
	ActionPutBucketNotification            Action = "s3:PutBucketNotification"
	ActionGetBucketWebsite                 Action = "s3:GetBucketWebsite"
	ActionPutBucketWebsite                 Action = "s3:PutBucketWebsite"
	ActionDeleteBucketWebsite              Action = "s3:DeleteBucketWebsite"
	ActionGetBucketLogging                 Action = "s3:GetBucketLogging"
	ActionPutBucketLogging                 Action = "s3:PutBucketLogging"
	ActionGetReplicationConfiguration      Action = "s3:GetReplicationConfiguration"
	ActionPutReplicationConfiguration      Action = "s3:PutReplicationConfiguration"
	ActionCreateBucket                     Action = "s3:CreateBucket"
	ActionDeleteBucket                     Action = "s3:DeleteBucket"
	ActionListBucket                       Action = "s3:ListBucket"
	ActionGetObject                        Action = "s3:GetObject"
	ActionRestoreObject                    Action = "s3:RestoreObject"
	ActionPutObject                        Action = "s3:PutObject"
	ActionDeleteObject                     Action = "s3:DeleteObject"
	ActionListMultipartUploadParts         Action = "s3:ListMultipartUploadParts"
	ActionAbortMultipartUpload             Action = "s3:AbortMultipartUpload"
)

// ErrNotGrantable is returned when a value is not an action that a grant may hold.
var ErrNotGrantable = errors.New("invalid or non-grantable action")

// grantableActions excludes bucket creation and deletion, which only admins
// and bucket owners may perform.
var grantableActions = []Action{
	ActionListBucket,
	ActionGetObject,
	ActionRestoreObject,
	ActionPutObject,
	ActionDeleteObject,
	ActionListMultipartUploadParts,
	ActionAbortMultipartUpload,
}

// IsGrantable reports whether the action may appear on a grant.
func (a Action) IsGrantable() bool {
	for _, grantable := range grantableActions {
		if a == grantable {
			return true
		}
	}
	return false
}

// ParseGrantableAction converts a requested value into a grantable Action.
func ParseGrantableAction(value string) (Action, error) {
	action := Action(value)
	if !action.IsGrantable() {
		return "", ErrNotGrantable
	}
	return action, nil
}
