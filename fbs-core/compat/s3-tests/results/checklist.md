# S3 Compatibility Checklist

Generated 2027-01-02 21:04 UTC from pinned `ceph/s3-tests` commit `5b3987116eca0b4b8fa57d6b10f3db57bab196b6`.

## Summary (AWS-passing subset)

| Metric | Count |
| --- | ---: |
| Passed | 459 |
| Failed | 189 |
| Errors | 2 |
| Skipped | 2 |
| Total in AWS-passing subset | 652 |
| Pass rate | 70.4% |
| Excluded (`fails_on_aws`) | 235 |

## Feature Areas

| Area | Pass | Fail | Error | Skip | Rate |
| --- | ---: | ---: | ---: | ---: | ---: |
| Encryption (SSE-C, SSE-S3, SSE-KMS) | 47 | 62 | 0 | 0 | 43% |
| Anonymous / presigned / auth | 15 | 25 | 0 | 0 | 38% |
| Bucket policy and Public Access Block | 17 | 18 | 2 | 0 | 46% |
| Other object read/write | 67 | 16 | 0 | 0 | 81% |
| ACLs and object ownership | 29 | 15 | 0 | 0 | 66% |
| Listing | 77 | 8 | 0 | 0 | 91% |
| Multipart | 26 | 8 | 0 | 0 | 76% |
| Versioning and delete markers | 29 | 7 | 0 | 1 | 78% |
| Bucket create / delete / head | 18 | 5 | 0 | 0 | 78% |
| CORS | 7 | 5 | 0 | 0 | 58% |
| Lifecycle | 13 | 5 | 0 | 1 | 68% |
| Browser POST uploads | 27 | 4 | 0 | 0 | 87% |
| Bucket logging | 1 | 3 | 0 | 0 | 25% |
| Checksums | 3 | 3 | 0 | 0 | 50% |
| Conditional requests | 18 | 2 | 0 | 0 | 90% |
| Tagging | 7 | 2 | 0 | 0 | 78% |
| Object Lock / retention / legal hold | 45 | 1 | 0 | 0 | 98% |
| Copy | 13 | 0 | 0 | 0 | 100% |

Legend: `[x]` passed, `[ ]` failed, `[!]` error, `[-]` skipped

## Encryption (SSE-C, SSE-S3, SSE-KMS) (47/109 passed)

- [x] test_bucket_policy_put_obj_kms_s3
- [x] test_copy_enc[sse-c-sse-c-STANDARD-STANDARD-1024]
- [x] test_copy_enc[sse-c-sse-c-STANDARD-STANDARD-1048576]
- [x] test_copy_enc[sse-c-sse-c-STANDARD-STANDARD-1]
- [x] test_copy_enc[sse-c-sse-c-STANDARD-STANDARD-8388608]
- [x] test_copy_enc[sse-c-sse-s3-STANDARD-STANDARD-1024]
- [x] test_copy_enc[sse-c-sse-s3-STANDARD-STANDARD-1048576]
- [x] test_copy_enc[sse-c-sse-s3-STANDARD-STANDARD-1]
- [x] test_copy_enc[sse-c-sse-s3-STANDARD-STANDARD-8388608]
- [x] test_copy_enc[sse-s3-sse-c-STANDARD-STANDARD-1024]
- [x] test_copy_enc[sse-s3-sse-c-STANDARD-STANDARD-1048576]
- [x] test_copy_enc[sse-s3-sse-c-STANDARD-STANDARD-1]
- [x] test_copy_enc[sse-s3-sse-c-STANDARD-STANDARD-8388608]
- [x] test_copy_enc[sse-s3-sse-s3-STANDARD-STANDARD-1024]
- [x] test_copy_enc[sse-s3-sse-s3-STANDARD-STANDARD-1048576]
- [x] test_copy_enc[sse-s3-sse-s3-STANDARD-STANDARD-1]
- [x] test_copy_enc[sse-s3-sse-s3-STANDARD-STANDARD-8388608]
- [x] test_delete_bucket_encryption_s3
- [x] test_encrypted_transfer_13b
- [x] test_encrypted_transfer_1MB
- [x] test_encrypted_transfer_1b
- [x] test_encrypted_transfer_1kb
- [x] test_encryption_key_no_sse_c
- [x] test_encryption_sse_c_invalid_md5
- [x] test_encryption_sse_c_method_head
- [x] test_encryption_sse_c_multipart_invalid_chunks_1
- [x] test_encryption_sse_c_multipart_invalid_chunks_2
- [x] test_encryption_sse_c_multipart_upload
- [x] test_encryption_sse_c_no_key
- [x] test_encryption_sse_c_no_md5
- [x] test_encryption_sse_c_present
- [x] test_encryption_sse_c_unaligned_multipart_upload
- [x] test_get_bucket_encryption_s3
- [x] test_non_multipart_sse_c_get_part
- [x] test_put_bucket_encryption_s3
- [x] test_put_obj_enc_conflict_bad_enc_kms
- [x] test_sse_kms_no_key
- [x] test_sse_s3_default_multipart_upload
- [x] test_sse_s3_default_post_object_authenticated_request
- [x] test_sse_s3_default_upload_1b
- [x] test_sse_s3_default_upload_1kb
- [x] test_sse_s3_default_upload_1mb
- [x] test_sse_s3_default_upload_8mb
- [x] test_sse_s3_encrypted_upload_1b
- [x] test_sse_s3_encrypted_upload_1kb
- [x] test_sse_s3_encrypted_upload_1mb
- [x] test_sse_s3_encrypted_upload_8mb
- [ ] test_bucket_policy_put_obj_kms_noenc
- [ ] test_bucket_policy_put_obj_s3_incorrect_algo_sse_s3
- [ ] test_bucket_policy_put_obj_s3_kms
- [ ] test_copy_enc[sse-c-sse-kms-STANDARD-STANDARD-1024]
- [ ] test_copy_enc[sse-c-sse-kms-STANDARD-STANDARD-1048576]
- [ ] test_copy_enc[sse-c-sse-kms-STANDARD-STANDARD-1]
- [ ] test_copy_enc[sse-c-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_enc[sse-kms-sse-c-STANDARD-STANDARD-1024]
- [ ] test_copy_enc[sse-kms-sse-c-STANDARD-STANDARD-1048576]
- [ ] test_copy_enc[sse-kms-sse-c-STANDARD-STANDARD-1]
- [ ] test_copy_enc[sse-kms-sse-c-STANDARD-STANDARD-8388608]
- [ ] test_copy_enc[sse-kms-sse-kms-STANDARD-STANDARD-1024]
- [ ] test_copy_enc[sse-kms-sse-kms-STANDARD-STANDARD-1048576]
- [ ] test_copy_enc[sse-kms-sse-kms-STANDARD-STANDARD-1]
- [ ] test_copy_enc[sse-kms-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_enc[sse-kms-sse-s3-STANDARD-STANDARD-1024]
- [ ] test_copy_enc[sse-kms-sse-s3-STANDARD-STANDARD-1048576]
- [ ] test_copy_enc[sse-kms-sse-s3-STANDARD-STANDARD-1]
- [ ] test_copy_enc[sse-kms-sse-s3-STANDARD-STANDARD-8388608]
- [ ] test_copy_enc[sse-s3-sse-kms-STANDARD-STANDARD-1024]
- [ ] test_copy_enc[sse-s3-sse-kms-STANDARD-STANDARD-1048576]
- [ ] test_copy_enc[sse-s3-sse-kms-STANDARD-STANDARD-1]
- [ ] test_copy_enc[sse-s3-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-c-sse-c-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-c-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-c-sse-s3-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-kms-sse-c-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-kms-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-kms-sse-s3-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-s3-sse-c-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-s3-sse-kms-STANDARD-STANDARD-8388608]
- [ ] test_copy_part_enc[sse-s3-sse-s3-STANDARD-STANDARD-8388608]
- [ ] test_delete_bucket_encryption_kms
- [ ] test_encryption_sse_c_deny_algo_with_bucket_policy
- [ ] test_encryption_sse_c_enforced_with_bucket_policy
- [ ] test_encryption_sse_c_multipart_bad_download
- [ ] test_encryption_sse_c_other_key
- [ ] test_encryption_sse_c_post_object_authenticated_request
- [ ] test_get_bucket_encryption_kms
- [ ] test_get_sse_c_encrypted_object_attributes
- [ ] test_multipart_sse_c_get_part
- [ ] test_put_bucket_encryption_kms
- [ ] test_put_obj_enc_conflict_c_kms
- [ ] test_put_obj_enc_conflict_s3_kms
- [ ] test_sse_kms_default_post_object_authenticated_request
- [ ] test_sse_kms_default_upload_1b
- [ ] test_sse_kms_default_upload_1kb
- [ ] test_sse_kms_default_upload_1mb
- [ ] test_sse_kms_default_upload_8mb
- [ ] test_sse_kms_method_head
- [ ] test_sse_kms_multipart_invalid_chunks_1
- [ ] test_sse_kms_multipart_invalid_chunks_2
- [ ] test_sse_kms_multipart_upload
- [ ] test_sse_kms_not_declared
- [ ] test_sse_kms_post_object_authenticated_request
- [ ] test_sse_kms_present
- [ ] test_sse_kms_read_declare
- [ ] test_sse_kms_transfer_13b
- [ ] test_sse_kms_transfer_1MB
- [ ] test_sse_kms_transfer_1b
- [ ] test_sse_kms_transfer_1kb
- [ ] test_sse_s3_default_method_head

## Anonymous / presigned / auth (15/40 passed)

- [x] test_object_create_bad_contentlength_mismatch_below_aws2
- [x] test_object_create_bad_md5_invalid_garbage_aws2
- [x] test_object_create_bad_ua_empty_aws2
- [x] test_object_create_bad_ua_none_aws2
- [x] test_object_anon_put
- [x] test_object_anon_put_write_access
- [x] test_object_put_authenticated
- [x] test_object_raw_authenticated
- [x] test_object_raw_authenticated_bucket_gone
- [x] test_object_raw_authenticated_object_gone
- [x] test_object_raw_get_x_amz_expires_not_expired
- [x] test_object_raw_get_x_amz_expires_not_expired_tenant
- [x] test_object_raw_response_headers
- [x] test_object_requestid_matches_header_on_error
- [x] test_object_write_expires
- [ ] test_bucket_create_bad_authorization_empty
- [ ] test_bucket_create_bad_authorization_invalid_aws2
- [ ] test_bucket_create_bad_authorization_none
- [ ] test_bucket_create_bad_date_after_today_aws2
- [ ] test_bucket_create_bad_date_before_epoch_aws2
- [ ] test_bucket_create_bad_date_before_today_aws2
- [ ] test_bucket_create_bad_date_empty_aws2
- [ ] test_bucket_create_bad_date_invalid_aws2
- [ ] test_bucket_create_bad_date_none_aws2
- [ ] test_bucket_create_bad_ua_empty_aws2
- [ ] test_bucket_create_bad_ua_none_aws2
- [ ] test_object_create_bad_authorization_empty
- [ ] test_object_create_bad_authorization_incorrect_aws2
- [ ] test_object_create_bad_authorization_invalid_aws2
- [ ] test_object_create_bad_authorization_none
- [ ] test_object_create_bad_date_after_end_aws2
- [ ] test_object_create_bad_date_before_epoch_aws2
- [ ] test_object_create_bad_date_before_today_aws2
- [ ] test_object_create_bad_date_empty_aws2
- [ ] test_object_create_bad_date_invalid_aws2
- [ ] test_object_create_bad_date_none_aws2
- [ ] test_object_raw_get_x_amz_expires_out_max_range
- [ ] test_object_raw_get_x_amz_expires_out_positive_range
- [ ] test_object_raw_get_x_amz_expires_out_range_zero
- [ ] test_object_raw_put_authenticated_expired

## Bucket policy and Public Access Block (17/37 passed)

- [x] test_bucket_policy
- [x] test_bucket_policy_acl
- [x] test_bucket_policy_get_obj_acl_existing_tag
- [x] test_bucket_policy_get_obj_existing_tag
- [x] test_bucket_policy_multipart
- [x] test_bucket_policy_put_obj_acl
- [x] test_bucket_policy_upload_part_copy
- [x] test_bucketv2_policy
- [x] test_bucketv2_policy_acl
- [x] test_get_authpublic_acl_bucket_policy_status
- [x] test_get_nonpublicpolicy_principal_bucket_policy_status
- [x] test_get_public_acl_bucket_policy_status
- [x] test_multipart_upload_on_a_bucket_with_policy
- [x] test_post_object_expired_policy
- [x] test_post_object_missing_policy_condition
- [x] test_post_object_request_missing_policy_specified_field
- [x] test_set_get_del_bucket_policy
- [ ] test_bucket_policy_allow_notprincipal
- [ ] test_bucket_policy_another_bucket
- [ ] test_bucket_policy_different_tenant
- [ ] test_bucket_policy_get_obj_tagging_existing_tag
- [ ] test_bucket_policy_put_obj_copy_source
- [ ] test_bucket_policy_put_obj_copy_source_meta
- [ ] test_bucket_policy_put_obj_grant
- [ ] test_bucket_policy_put_obj_request_obj_tag
- [ ] test_bucket_policy_put_obj_s3_noenc
- [ ] test_bucket_policy_put_obj_tagging_existing_tag
- [ ] test_bucket_policy_set_condition_operator_end_with_IfExists
- [ ] test_bucket_policy_tenanted_bucket
- [ ] test_bucketv2_policy_another_bucket
- [ ] test_get_bucket_policy_status
- [ ] test_get_nonpublicpolicy_acl_bucket_policy_status
- [ ] test_get_publicpolicy_acl_bucket_policy_status
- [ ] test_head_object_404_with_policy_prefix
- [ ] test_put_bucket_logging_policy_wildcard
- [!] test_bucket_policy_deny_self_denied_policy
- [!] test_bucket_policy_deny_self_denied_policy_confirm_header

## Other object read/write (67/83 passed)

- [x] test_object_create_amz_date_and_no_date
- [x] test_object_create_bad_contentlength_empty
- [x] test_object_create_bad_contentlength_negative
- [x] test_object_create_bad_contenttype_empty
- [x] test_object_create_bad_contenttype_invalid
- [x] test_object_create_bad_contenttype_none
- [x] test_object_create_bad_expect_empty
- [x] test_object_create_bad_expect_none
- [x] test_object_create_bad_md5_bad
- [x] test_object_create_bad_md5_invalid_short
- [x] test_object_create_bad_md5_none
- [x] test_object_create_date_and_amz_date
- [x] test_100_continue
- [x] test_100_continue_error_retry
- [x] test_access_bucket_private_object_private
- [x] test_access_bucket_private_object_publicread
- [x] test_access_bucket_private_objectv2_private
- [x] test_access_bucket_private_objectv2_publicread
- [x] test_atomic_dual_write_1mb
- [x] test_atomic_dual_write_4mb
- [x] test_atomic_dual_write_8mb
- [x] test_atomic_read_1mb
- [x] test_atomic_read_4mb
- [x] test_atomic_read_8mb
- [x] test_atomic_write_1mb
- [x] test_atomic_write_4mb
- [x] test_atomic_write_8mb
- [x] test_basic_key_count
- [x] test_bucket_notexist
- [x] test_bucketv2_notexist
- [x] test_get_object_attributes
- [x] test_multi_object_delete
- [x] test_multi_object_delete_key_limit
- [x] test_multi_objectv2_delete
- [x] test_multi_objectv2_delete_key_limit
- [x] test_object_delete_key_bucket_gone
- [x] test_object_head_zero_bytes
- [x] test_object_metadata_replaced_on_put
- [x] test_object_raw_get
- [x] test_object_raw_get_bucket_gone
- [x] test_object_raw_get_object_gone
- [x] test_object_read_not_exist
- [x] test_object_set_get_metadata_none_to_empty
- [x] test_object_set_get_metadata_none_to_good
- [x] test_object_set_get_metadata_overwrite_to_empty
- [x] test_object_write_cache_control
- [x] test_object_write_check_etag
- [x] test_object_write_file
- [x] test_object_write_read_update_read_delete
- [x] test_object_write_to_nonexist_bucket
- [x] test_object_write_with_chunked_transfer_encoding
- [x] test_put_delete_tags
- [x] test_put_excess_key_tags
- [x] test_put_excess_tags
- [x] test_put_excess_val_tags
- [x] test_put_max_kvsize_tags
- [x] test_put_max_tags
- [x] test_put_modify_tags
- [x] test_put_obj_enc_conflict_c_s3
- [x] test_put_obj_with_tags
- [x] test_ranged_big_request_response_code
- [x] test_ranged_request_empty_object
- [x] test_ranged_request_invalid_range
- [x] test_ranged_request_response_code
- [x] test_ranged_request_return_trailing_bytes_response_code
- [x] test_ranged_request_skip_leading_bytes_response_code
- [x] test_generate
- [ ] test_object_create_bad_contentlength_none
- [ ] test_object_create_bad_expect_mismatch
- [ ] test_object_create_bad_md5_empty
- [ ] test_access_bucket_private_object_publicreadwrite
- [ ] test_access_bucket_private_objectv2_publicreadwrite
- [ ] test_access_bucket_publicread_object_private
- [ ] test_access_bucket_publicread_object_publicread
- [ ] test_access_bucket_publicread_object_publicreadwrite
- [ ] test_access_bucket_publicreadwrite_object_private
- [ ] test_access_bucket_publicreadwrite_object_publicread
- [ ] test_access_bucket_publicreadwrite_object_publicreadwrite
- [ ] test_create_bucket_object_writer
- [ ] test_get_object_torrent
- [ ] test_object_content_encoding_aws_chunked
- [ ] test_object_read_unreadable
- [ ] test_object_set_get_unicode_metadata

## ACLs and object ownership (29/44 passed)

- [x] test_bucket_put_bad_canned_acl
- [x] test_object_acl_create_contentlength_none
- [x] test_bucket_acl_canned
- [x] test_bucket_acl_canned_authenticatedread
- [x] test_bucket_acl_canned_private_to_private
- [x] test_bucket_acl_canned_publicreadwrite
- [x] test_bucket_acl_default
- [x] test_bucket_acl_revoke_all
- [x] test_bucket_concurrent_set_canned_acl
- [x] test_bucket_create_delete_bucket_ownership
- [x] test_cors_presigned_put_object_tenant_with_acl
- [x] test_cors_presigned_put_object_with_acl
- [x] test_ignore_public_acls
- [x] test_object_acl_canned
- [x] test_object_acl_canned_authenticatedread
- [x] test_object_acl_canned_bucketownerfullcontrol
- [x] test_object_acl_canned_bucketownerread
- [x] test_object_acl_canned_during_create
- [x] test_object_acl_canned_publicreadwrite
- [x] test_object_acl_default
- [x] test_object_acl_full_control_verify_attributes
- [x] test_object_copy_canned_acl
- [x] test_object_presigned_put_object_with_acl
- [x] test_object_presigned_put_object_with_acl_tenant
- [x] test_object_put_acl_mtime
- [x] test_object_raw_authenticated_bucket_acl
- [x] test_object_raw_authenticated_object_acl
- [x] test_object_raw_get_bucket_acl
- [x] test_put_bucket_acl_grant_group_read
- [ ] test_bucket_acl_grant_email_not_exist
- [ ] test_bucket_acl_grant_nonexist_user
- [ ] test_bucket_logging_owner
- [ ] test_bucket_recreate_new_acl
- [ ] test_bucket_recreate_overwrite_acl
- [ ] test_create_bucket_bucket_owner_enforced
- [ ] test_create_bucket_bucket_owner_preferred
- [ ] test_expected_bucket_owner
- [ ] test_get_tags_acl_public
- [ ] test_list_multipart_upload_owner
- [ ] test_object_raw_get_object_acl
- [ ] test_put_bucket_ownership_bucket_owner_enforced
- [ ] test_put_bucket_ownership_bucket_owner_preferred
- [ ] test_put_bucket_ownership_object_writer
- [ ] test_put_tags_acl_public

## Listing (77/85 passed)

- [x] test_bucket_list_delimiter_alt
- [x] test_bucket_list_delimiter_basic
- [x] test_bucket_list_delimiter_dot
- [x] test_bucket_list_delimiter_empty
- [x] test_bucket_list_delimiter_none
- [x] test_bucket_list_delimiter_not_exist
- [x] test_bucket_list_delimiter_percentage
- [x] test_bucket_list_delimiter_prefix
- [x] test_bucket_list_delimiter_prefix_ends_with_delimiter
- [x] test_bucket_list_delimiter_prefix_underscore
- [x] test_bucket_list_delimiter_unreadable
- [x] test_bucket_list_delimiter_whitespace
- [x] test_bucket_list_distinct
- [x] test_bucket_list_empty
- [x] test_bucket_list_many
- [x] test_bucket_list_marker_after_list
- [x] test_bucket_list_marker_empty
- [x] test_bucket_list_marker_none
- [x] test_bucket_list_marker_not_in_list
- [x] test_bucket_list_marker_unreadable
- [x] test_bucket_list_maxkeys_invalid
- [x] test_bucket_list_maxkeys_none
- [x] test_bucket_list_maxkeys_one
- [x] test_bucket_list_maxkeys_zero
- [x] test_bucket_list_objects_anonymous
- [x] test_bucket_list_objects_anonymous_fail
- [x] test_bucket_list_prefix_alt
- [x] test_bucket_list_prefix_basic
- [x] test_bucket_list_prefix_delimiter_alt
- [x] test_bucket_list_prefix_delimiter_basic
- [x] test_bucket_list_prefix_delimiter_delimiter_not_exist
- [x] test_bucket_list_prefix_delimiter_prefix_delimiter_not_exist
- [x] test_bucket_list_prefix_delimiter_prefix_not_exist
- [x] test_bucket_list_prefix_empty
- [x] test_bucket_list_prefix_none
- [x] test_bucket_list_prefix_not_exist
- [x] test_bucket_list_special_prefix
- [x] test_bucket_listv2_both_continuationtoken_startafter
- [x] test_bucket_listv2_continuationtoken
- [x] test_bucket_listv2_delimiter_alt
- [x] test_bucket_listv2_delimiter_basic
- [x] test_bucket_listv2_delimiter_dot
- [x] test_bucket_listv2_delimiter_empty
- [x] test_bucket_listv2_delimiter_none
- [x] test_bucket_listv2_delimiter_not_exist
- [x] test_bucket_listv2_delimiter_percentage
- [x] test_bucket_listv2_delimiter_prefix
- [x] test_bucket_listv2_delimiter_prefix_ends_with_delimiter
- [x] test_bucket_listv2_delimiter_prefix_underscore
- [x] test_bucket_listv2_delimiter_unreadable
- [x] test_bucket_listv2_delimiter_whitespace
- [x] test_bucket_listv2_fetchowner_defaultempty
- [x] test_bucket_listv2_fetchowner_empty
- [x] test_bucket_listv2_fetchowner_notempty
- [x] test_bucket_listv2_many
- [x] test_bucket_listv2_maxkeys_none
- [x] test_bucket_listv2_maxkeys_one
- [x] test_bucket_listv2_maxkeys_zero
- [x] test_bucket_listv2_objects_anonymous
- [x] test_bucket_listv2_objects_anonymous_fail
- [x] test_bucket_listv2_prefix_alt
- [x] test_bucket_listv2_prefix_basic
- [x] test_bucket_listv2_prefix_delimiter_alt
- [x] test_bucket_listv2_prefix_delimiter_basic
- [x] test_bucket_listv2_prefix_delimiter_delimiter_not_exist
- [x] test_bucket_listv2_prefix_delimiter_prefix_delimiter_not_exist
- [x] test_bucket_listv2_prefix_delimiter_prefix_not_exist
- [x] test_bucket_listv2_prefix_empty
- [x] test_bucket_listv2_prefix_none
- [x] test_bucket_listv2_prefix_not_exist
- [x] test_bucket_listv2_prefix_unreadable
- [x] test_bucket_listv2_startafter_after_list
- [x] test_bucket_listv2_startafter_not_in_list
- [x] test_bucket_listv2_startafter_unreadable
- [x] test_buckets_create_then_list
- [x] test_buckets_list_ctime
- [x] test_list_buckets_paginated
- [ ] test_bucket_list_delimiter_not_skip_special
- [ ] test_bucket_list_encoding_basic
- [ ] test_bucket_list_prefix_unreadable
- [ ] test_bucket_list_return_data
- [ ] test_bucket_listv2_continuationtoken_empty
- [ ] test_bucket_listv2_encoding_basic
- [ ] test_list_buckets_bad_auth
- [ ] test_list_buckets_invalid_auth

## Multipart (26/34 passed)

- [x] test_abort_multipart_upload
- [x] test_abort_multipart_upload_not_found
- [x] test_atomic_multipart_upload_write
- [x] test_get_single_multipart_object_attributes
- [x] test_list_multipart_upload
- [x] test_multipart_copy_improper_range
- [x] test_multipart_copy_invalid_range
- [x] test_multipart_copy_multiple_sizes
- [x] test_multipart_copy_small
- [x] test_multipart_copy_special_names
- [x] test_multipart_copy_without_range
- [x] test_multipart_get_part
- [x] test_multipart_single_get_part
- [x] test_multipart_upload
- [x] test_multipart_upload_complete_without_create
- [x] test_multipart_upload_contents
- [x] test_multipart_upload_empty
- [x] test_multipart_upload_incorrect_etag
- [x] test_multipart_upload_missing_part
- [x] test_multipart_upload_multiple_sizes
- [x] test_multipart_upload_overwrite_existing_object
- [x] test_multipart_upload_resend_part
- [x] test_multipart_upload_size_too_small
- [x] test_multipart_upload_small
- [x] test_non_multipart_get_part
- [x] test_upload_part_copy_percent_encoded_key
- [ ] test_get_multipart_object_attributes
- [ ] test_get_paginated_multipart_object_attributes
- [ ] test_multipart_resend_first_finishes_last
- [ ] test_multipart_use_cksum_helper_crc32
- [ ] test_multipart_use_cksum_helper_crc32c
- [ ] test_multipart_use_cksum_helper_crc64nvme
- [ ] test_multipart_use_cksum_helper_sha1
- [ ] test_multipart_use_cksum_helper_sha256

## Versioning and delete markers (29/37 passed)

- [x] test_delete_marker_suspended
- [x] test_delete_marker_versioned
- [x] test_get_versioned_object_attributes
- [x] test_multipart_copy_versioned
- [x] test_object_copy_versioned_bucket
- [x] test_object_copy_versioned_url_encoding
- [x] test_object_copy_versioning_multipart_upload
- [x] test_object_lock_put_obj_retention_versionid
- [x] test_object_lock_suspend_versioning
- [x] test_versioned_concurrent_object_create_and_remove
- [x] test_versioned_concurrent_object_create_concurrent_remove
- [x] test_versioned_object_acl
- [x] test_versioned_object_acl_no_version_specified
- [x] test_versioning_bucket_create_suspend
- [x] test_versioning_copy_obj_version
- [x] test_versioning_multi_object_delete
- [x] test_versioning_multi_object_delete_with_marker
- [x] test_versioning_multi_object_delete_with_marker_create
- [x] test_versioning_obj_create_overwrite_multipart
- [x] test_versioning_obj_create_read_remove
- [x] test_versioning_obj_create_read_remove_head
- [x] test_versioning_obj_create_versions_remove_all
- [x] test_versioning_obj_list_marker
- [x] test_versioning_obj_plain_null_version_overwrite
- [x] test_versioning_obj_plain_null_version_overwrite_suspended
- [x] test_versioning_obj_plain_null_version_removal
- [x] test_versioning_obj_suspend_versions
- [x] test_versioning_obj_suspended_copy
- [x] test_versioning_stack_delete_merkers
- [ ] test_bucket_list_return_data_versioning
- [ ] test_delete_marker_expiration
- [ ] test_delete_marker_nonversioned
- [ ] test_versioning_bucket_atomic_upload_return_version_id
- [ ] test_versioning_bucket_multipart_upload_return_version_id
- [ ] test_versioning_concurrent_multi_object_delete
- [ ] test_versioning_obj_create_versions_remove_special_names
- [-] test_lifecycle_plain_null_version_current_transition

## Bucket create / delete / head (18/23 passed)

- [x] test_bucket_create_bad_contentlength_empty
- [x] test_bucket_create_bad_contentlength_negative
- [x] test_bucket_create_bad_contentlength_none
- [x] test_bucket_create_bad_expect_empty
- [x] test_bucket_create_contentlength_none
- [x] test_bucket_create_delete
- [x] test_bucket_create_exists_nonowner
- [x] test_bucket_create_naming_bad_short_one
- [x] test_bucket_create_naming_bad_short_two
- [x] test_bucket_create_naming_good_contains_hyphen
- [x] test_bucket_create_naming_good_contains_period
- [x] test_bucket_create_naming_good_long_63
- [x] test_bucket_create_naming_good_starts_alpha
- [x] test_bucket_create_naming_good_starts_digit
- [x] test_bucket_delete_nonempty
- [x] test_bucket_delete_notexist
- [x] test_bucket_head
- [x] test_bucket_head_notexist
- [ ] test_bucket_create_bad_expect_mismatch
- [ ] test_bucket_create_exists
- [ ] test_bucket_create_special_key_names
- [ ] test_bucket_get_location
- [ ] test_bucket_recreate_not_overriding

## CORS (7/12 passed)

- [x] test_cors_header_option
- [x] test_cors_origin_wildcard
- [x] test_cors_presigned_get_object
- [x] test_cors_presigned_get_object_tenant
- [x] test_cors_presigned_put_object
- [x] test_cors_presigned_put_object_tenant
- [x] test_set_cors
- [ ] test_cors_origin_response
- [ ] test_cors_presigned_get_object_tenant_v2
- [ ] test_cors_presigned_get_object_v2
- [ ] test_cors_presigned_put_object_tenant_v2
- [ ] test_cors_presigned_put_object_v2

## Lifecycle (13/19 passed)

- [x] test_lifecycle_delete
- [x] test_lifecycle_expiration_days0
- [x] test_lifecycle_get
- [x] test_lifecycle_id_too_long
- [x] test_lifecycle_same_id
- [x] test_lifecycle_set
- [x] test_lifecycle_set_date
- [x] test_lifecycle_set_deletemarker
- [x] test_lifecycle_set_empty_filter
- [x] test_lifecycle_set_filter
- [x] test_lifecycle_set_multipart
- [x] test_lifecycle_set_noncurrent
- [x] test_lifecycle_transition_set_invalid_date
- [ ] test_lifecycle_expiration_header_head
- [ ] test_lifecycle_expiration_header_put
- [ ] test_lifecycle_get_no_id
- [ ] test_lifecycle_invalid_status
- [ ] test_lifecycle_set_invalid_date
- [-] test_lifecycle_set_noncurrent_transition

## Browser POST uploads (27/31 passed)

- [x] test_post_object_anonymous_request
- [x] test_post_object_authenticated_no_content_type
- [x] test_post_object_authenticated_request
- [x] test_post_object_authenticated_request_bad_access_key
- [x] test_post_object_condition_is_case_sensitive
- [x] test_post_object_empty_conditions
- [x] test_post_object_expires_is_case_sensitive
- [x] test_post_object_ignored_header
- [x] test_post_object_invalid_access_key
- [x] test_post_object_invalid_content_length_argument
- [x] test_post_object_invalid_date_format
- [x] test_post_object_invalid_request_field_value
- [x] test_post_object_invalid_signature
- [x] test_post_object_missing_conditions_list
- [x] test_post_object_missing_content_length_argument
- [x] test_post_object_missing_expires_condition
- [x] test_post_object_missing_signature
- [x] test_post_object_no_key_specified
- [x] test_post_object_set_invalid_success_code
- [x] test_post_object_set_key_from_filename
- [x] test_post_object_set_success_code
- [x] test_post_object_upload_larger_than_chunk
- [x] test_post_object_upload_size_below_minimum
- [x] test_post_object_upload_size_limit_exceeded
- [x] test_post_object_upload_size_rgw_chunk_size_bug
- [x] test_post_object_user_specified_header
- [x] test_post_object_wrong_bucket
- [ ] test_post_object_case_insensitive_condition_fields
- [ ] test_post_object_escaped_field_values
- [ ] test_post_object_success_redirect_action
- [ ] test_post_object_upload_checksum

## Bucket logging (1/4 passed)

- [x] test_rm_bucket_logging
- [ ] test_put_bucket_logging
- [ ] test_put_bucket_logging_errors
- [ ] test_put_bucket_logging_permissions

## Checksums (3/6 passed)

- [x] test_get_checksum_object_attributes
- [x] test_get_multipart_checksum_object_attributes
- [x] test_multipart_reupload_checksum_and_etag
- [ ] test_multipart_checksum_sha256
- [ ] test_object_checksum_crc64nvme
- [ ] test_object_checksum_sha256

## Conditional requests (18/20 passed)

- [x] test_copy_object_ifmatch_good
- [x] test_copy_object_ifnonematch_failed
- [x] test_get_object_ifmatch_failed
- [x] test_get_object_ifmatch_good
- [x] test_get_object_ifmodifiedsince_failed
- [x] test_get_object_ifmodifiedsince_good
- [x] test_get_object_ifnonematch_failed
- [x] test_get_object_ifnonematch_good
- [x] test_get_object_ifunmodifiedsince_failed
- [x] test_get_object_ifunmodifiedsince_good
- [x] test_multipart_put_current_object_if_match
- [x] test_multipart_put_current_object_if_none_match
- [x] test_multipart_put_object_if_match
- [x] test_put_current_object_if_match
- [x] test_put_current_object_if_none_match
- [x] test_put_object_current_if_match
- [x] test_put_object_if_match
- [x] test_put_object_ifmatch_failed
- [ ] test_copy_object_ifmatch_failed
- [ ] test_copy_object_ifnonematch_good

## Tagging (7/9 passed)

- [x] test_get_obj_head_tagging
- [x] test_get_obj_tagging
- [x] test_lifecycle_expiration_header_and_tags_head
- [x] test_post_object_tags_anonymous_request
- [x] test_post_object_tags_authenticated_request
- [x] test_set_bucket_tagging
- [x] test_set_multipart_tagging
- [ ] test_delete_tags_obj_public
- [ ] test_lifecycle_expiration_header_tags_head

## Object Lock / retention / legal hold (45/46 passed)

- [x] test_block_public_object_canned_acls
- [x] test_block_public_policy
- [x] test_block_public_policy_with_principal
- [x] test_block_public_put_bucket_acls
- [x] test_block_public_restrict_public_buckets
- [x] test_get_public_block_deny_bucket_policy
- [x] test_get_undefined_public_block
- [x] test_object_lock_changing_mode_from_compliance
- [x] test_object_lock_changing_mode_from_governance_with_bypass
- [x] test_object_lock_delete_multipart_object_with_legal_hold_on
- [x] test_object_lock_delete_multipart_object_with_retention
- [x] test_object_lock_delete_object_with_legal_hold_off
- [x] test_object_lock_delete_object_with_legal_hold_on
- [x] test_object_lock_delete_object_with_retention
- [x] test_object_lock_delete_object_with_retention_and_marker
- [x] test_object_lock_get_legal_hold
- [x] test_object_lock_get_legal_hold_invalid_bucket
- [x] test_object_lock_get_obj_lock
- [x] test_object_lock_get_obj_lock_invalid_bucket
- [x] test_object_lock_get_obj_metadata
- [x] test_object_lock_get_obj_retention
- [x] test_object_lock_get_obj_retention_invalid_bucket
- [x] test_object_lock_get_obj_retention_iso8601
- [x] test_object_lock_multi_delete_object_with_retention
- [x] test_object_lock_put_legal_hold
- [x] test_object_lock_put_legal_hold_invalid_bucket
- [x] test_object_lock_put_legal_hold_invalid_status
- [x] test_object_lock_put_obj_lock
- [x] test_object_lock_put_obj_lock_enable_after_create
- [x] test_object_lock_put_obj_lock_invalid_bucket
- [x] test_object_lock_put_obj_lock_invalid_days
- [x] test_object_lock_put_obj_lock_invalid_mode
- [x] test_object_lock_put_obj_lock_invalid_status
- [x] test_object_lock_put_obj_lock_invalid_years
- [x] test_object_lock_put_obj_lock_with_days_and_years
- [x] test_object_lock_put_obj_retention
- [x] test_object_lock_put_obj_retention_increase_period
- [x] test_object_lock_put_obj_retention_invalid_bucket
- [x] test_object_lock_put_obj_retention_invalid_mode
- [x] test_object_lock_put_obj_retention_override_default_retention
- [x] test_object_lock_put_obj_retention_shorten_period
- [x] test_object_lock_put_obj_retention_shorten_period_bypass
- [x] test_object_lock_uploading_obj
- [x] test_put_get_delete_public_block
- [x] test_put_public_block
- [ ] test_object_lock_changing_mode_from_governance_without_bypass

## Copy (13/13 passed)

- [x] test_object_copy_16m
- [x] test_object_copy_bucket_not_found
- [x] test_object_copy_diff_bucket
- [x] test_object_copy_key_not_found
- [x] test_object_copy_not_owned_bucket
- [x] test_object_copy_not_owned_object_bucket
- [x] test_object_copy_replacing_metadata
- [x] test_object_copy_retaining_metadata
- [x] test_object_copy_same_bucket
- [x] test_object_copy_to_itself
- [x] test_object_copy_to_itself_with_metadata
- [x] test_object_copy_verify_contenttype
- [x] test_object_copy_zero_size

