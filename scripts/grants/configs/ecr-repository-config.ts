import { GrantConfig } from '../types';

// ecr:GetAuthorizationToken has no resource type, so AWS only accepts "*" for
// it. The token alone grants nothing: pull and push stay limited to this
// repository's ARN.
const AUTH_TOKEN_REASON =
  'ecr:GetAuthorizationToken only accepts Resource "*" (it has no resource type). The token alone grants nothing: image access stays scoped to this repository.';

// No endpointService: pulling through VPC endpoints needs ecr.api, ecr.dkr and
// the S3 gateway, which one `endpoint` option can't express. Use
// grantEndpointAccess for the network side instead.
export const ECR_REPOSITORY_GRANT_CONFIG: GrantConfig = {
  tsFile: 'aws/ecrRepository.ts',
  pyFile: 'aws/ecr_repository.py',
  className: 'EcrRepository',
  arnProperty: 'arn',
  supportsPaths: false,
  baseArnOnly: true,
  grants: [
    {
      method: 'grantPull',
      actions: [
        'ecr:BatchCheckLayerAvailability',
        'ecr:BatchGetImage',
        'ecr:GetDownloadUrlForLayer',
      ],
      unscopedActions: ['ecr:GetAuthorizationToken'],
      unscopedReason: AUTH_TOKEN_REASON,
    },
    {
      method: 'grantPush',
      // BatchGetImage: docker and buildx read the manifest back during a push.
      actions: [
        'ecr:BatchCheckLayerAvailability',
        'ecr:BatchGetImage',
        'ecr:CompleteLayerUpload',
        'ecr:InitiateLayerUpload',
        'ecr:PutImage',
        'ecr:UploadLayerPart',
      ],
      unscopedActions: ['ecr:GetAuthorizationToken'],
      unscopedReason: AUTH_TOKEN_REASON,
    },
  ],
};
