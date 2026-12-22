# Rendered into terraform.tfvars (git-ignored) by tools/tf.sh with `op inject` when the 1Password CLI is
# signed in. Every op:// reference names an item in the vault ARGUS_OP_VAULT (default "argus"); deploy/terraform/org/README.md lists them.
aws_region        = "eu-central-1"
admin_user_name   = "{{ op://argus/aws-org/admin_user_name }}"
admin_email       = "{{ op://argus/aws-org/admin_email }}"
admin_given_name  = "{{ op://argus/aws-org/admin_given_name }}"
admin_family_name = "{{ op://argus/aws-org/admin_family_name }}"
budget_email      = "{{ op://argus/aws-org/budget_email }}"

accounts = {
  "argus-dev" = { email = "{{ op://argus/aws-org/argus_dev_root_email }}", ou = "dev" }
}
