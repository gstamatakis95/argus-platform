# Rendered into terraform.tfvars (git-ignored) by tools/tf.sh with `op inject` when the 1Password CLI is
# signed in. Every op:// reference names an item in the vault ARGUS_OP_VAULT (default "argus"); deploy/terraform/org/README.md lists them.
aws_region           = "eu-central-1"
account_id           = "{{ op://argus/aws-argus-dev/account_id }}"
github_owner         = "{{ op://argus/github/owner }}"
github_repository    = "{{ op://argus/github/repository }}"
github_owner_id      = "{{ op://argus/github/owner_id }}"
github_repository_id = "{{ op://argus/github/repository_id }}"
budget_email         = "{{ op://argus/aws-org/budget_email }}"
