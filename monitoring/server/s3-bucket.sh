#!/usr/bin/env bash
#
# Makes the monitoring bucket and the role the monitoring VM uses to reach it,
# with the AWS CLI, from your laptop. Run once; everything it makes is named
# below. docs/MONITORING.md, "Day one", step 2.
#
#   monitoring/server/s3-bucket.sh                     teamup-monitoring in ap-south-1
#   monitoring/server/s3-bucket.sh my-bucket eu-west-1
#
# The bucket is private, encrypted, refuses plain HTTP, and its objects are
# never public. OpenObserve deletes what is past retention itself, so no
# lifecycle rule is needed; one that expires everything after 400 days is set
# as a backstop.
set -euo pipefail
BUCKET="${1:-teamup-monitoring}"
REGION="${2:-ap-south-1}"
ROLE=teamup-monitoring-role
HERE="$(cd "$(dirname "$0")" && pwd)"

if [ "$REGION" = us-east-1 ]; then
  aws s3api create-bucket --bucket "$BUCKET" --region "$REGION"
else
  aws s3api create-bucket --bucket "$BUCKET" --region "$REGION" --create-bucket-configuration "LocationConstraint=$REGION"
fi
aws s3api put-public-access-block --bucket "$BUCKET" \
  --public-access-block-configuration BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
aws s3api put-bucket-encryption --bucket "$BUCKET" \
  --server-side-encryption-configuration '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
aws s3api put-bucket-policy --bucket "$BUCKET" --policy "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Sid\":\"TLSOnly\",\"Effect\":\"Deny\",\"Principal\":\"*\",\"Action\":\"s3:*\",\"Resource\":[\"arn:aws:s3:::$BUCKET\",\"arn:aws:s3:::$BUCKET/*\"],\"Condition\":{\"Bool\":{\"aws:SecureTransport\":\"false\"}}}]}"
aws s3api put-bucket-lifecycle-configuration --bucket "$BUCKET" \
  --lifecycle-configuration '{"Rules":[{"ID":"backstop","Status":"Enabled","Filter":{},"Expiration":{"Days":400},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":2}}]}'

# The role an EC2 instance takes, with only the policy above.
aws iam create-role --role-name "$ROLE" --assume-role-policy-document \
  '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}' >/dev/null
sed "s/teamup-monitoring/$BUCKET/g" "$HERE/s3-policy.json" > /tmp/teamup-monitoring-policy.json
aws iam put-role-policy --role-name "$ROLE" --policy-name openobserve-bucket \
  --policy-document file:///tmp/teamup-monitoring-policy.json
rm -f /tmp/teamup-monitoring-policy.json
aws iam create-instance-profile --instance-profile-name "$ROLE" >/dev/null
aws iam add-role-to-instance-profile --instance-profile-name "$ROLE" --role-name "$ROLE"

echo "Bucket $BUCKET in $REGION and instance profile $ROLE are ready."
echo "Attach $ROLE to the monitoring instance (EC2, Actions, Security, Modify IAM role),"
echo "and put OO_S3_BUCKET=$BUCKET and OO_S3_REGION=$REGION in its .env."
