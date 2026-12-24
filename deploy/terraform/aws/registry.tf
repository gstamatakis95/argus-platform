# The private image registry (ECR) the deploy workflow pushes to and the k3s node pulls from: the image
# and the Helm chart (an OCI artifact, in the repository `argus` because helm push names it after the chart). Images are scanned when pushed, and old ones are removed so the storage stays
# small ($0.10 a GB a month).
#
# Tags are the commit they were built from. They can be pushed again, so a deploy of the same commit can be repeated.

# Nothing is pushed to `access` any more, since the app holds what was in it. It stays because ECR does not delete a
# repository that has images: empty it by hand, then take it out of this list.

locals {
  repositories = toset(["app", "access", "argus"])
}

resource "aws_ecr_repository" "main" {
  for_each = local.repositories

  name                 = "${local.name}/${each.key}"
  image_tag_mutability = "MUTABLE"

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }

  tags = { Name = "${local.name}/${each.key}" }
}

resource "aws_ecr_lifecycle_policy" "main" {
  for_each = aws_ecr_repository.main

  repository = each.value.name
  policy = jsonencode({
    rules = [{
      rulePriority = 1
      description  = "Keep the newest ${var.registry_keep_images} images"
      selection = {
        tagStatus   = "any"
        countType   = "imageCountMoreThan"
        countNumber = var.registry_keep_images
      }
      action = { type = "expire" }
    }]
  })
}
