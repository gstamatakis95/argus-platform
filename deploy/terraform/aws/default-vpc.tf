# The default VPC AWS puts in every account and region. Argus does not use it. Terraform takes it over, never deletes it,
# and closes it: a server started in it by mistake gets no public address and no traffic in or out.

resource "aws_default_vpc" "unused" {
  tags = { Name = "default-unused" }
}

resource "aws_default_subnet" "unused" {
  for_each = toset(data.aws_availability_zones.available.names)

  availability_zone       = each.key
  map_public_ip_on_launch = false

  tags = { Name = "default-unused-${each.key}" }

  depends_on = [aws_default_vpc.unused]
}

# No rule listed: Terraform removes the ones AWS put there.
resource "aws_default_security_group" "unused" {
  vpc_id = aws_default_vpc.unused.id

  tags = { Name = "default-unused" }
}
