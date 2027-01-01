# RDS for PostgreSQL 17 (docs/pages/hosting.html): db.t4g.small, 20 GB gp3, encrypted, private, 7 days of backups
# with point-in-time restore. The master password is an RDS-managed secret in Secrets Manager (rotated by RDS), so it
# never passes through Terraform or its state. The parameter group loads pg_stat_statements and the settings Datadog
# Database Monitoring asks for. The datadog user and its grants, and the extensions of
# search (pgvector, fuzzystrmatch), are created by the platform chart, not here. The search index is in this database.

resource "aws_db_subnet_group" "main" {
  name       = local.name
  subnet_ids = aws_subnet.private[*].id

  tags = { Name = local.name }
}

resource "aws_db_parameter_group" "postgres" {
  name        = "${local.name}-postgres17"
  family      = "postgres17"
  description = "Argus PostgreSQL 17 with pg_stat_statements for Datadog DBM."

  # Static: takes effect after the next reboot (the first boot of a new instance applies it).
  parameter {
    name         = "shared_preload_libraries"
    value        = "pg_stat_statements"
    apply_method = "pending-reboot"
  }
  parameter {
    name         = "track_activity_query_size"
    value        = "4096"
    apply_method = "pending-reboot"
  }
  parameter {
    name  = "pg_stat_statements.track"
    value = "all"
  }
  parameter {
    name         = "pg_stat_statements.max"
    value        = "10000"
    apply_method = "pending-reboot"
  }
  # These two equal the defaults of AWS, which reports them as pending-reboot. Another method here would show up as a
  # change in every plan.
  parameter {
    name         = "track_io_timing"
    value        = "1"
    apply_method = "pending-reboot"
  }
  parameter {
    name         = "rds.force_ssl"
    value        = "1"
    apply_method = "pending-reboot"
  }

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_db_instance" "main" {
  identifier     = local.name
  engine         = "postgres"
  engine_version = var.rds_engine_version
  instance_class = var.rds_instance_class

  allocated_storage     = var.rds_allocated_storage_gb
  max_allocated_storage = var.rds_max_allocated_storage_gb
  storage_type          = "gp3"
  storage_encrypted     = true

  db_name                     = "argus"
  username                    = "argus_admin"
  manage_master_user_password = true

  db_subnet_group_name   = aws_db_subnet_group.main.name
  vpc_security_group_ids = [aws_security_group.rds.id]
  publicly_accessible    = false
  multi_az               = false
  parameter_group_name   = aws_db_parameter_group.postgres.name
  ca_cert_identifier     = "rds-ca-rsa2048-g1"

  # Automated backups for 7 days give point-in-time restore to any second in that window.
  backup_retention_period  = 7
  backup_window            = "02:00-03:00"
  maintenance_window       = "sun:03:30-sun:04:30"
  copy_tags_to_snapshot    = true
  delete_automated_backups = false

  auto_minor_version_upgrade  = true
  allow_major_version_upgrade = false
  apply_immediately           = false

  performance_insights_enabled          = true
  performance_insights_retention_period = 7

  deletion_protection       = true
  skip_final_snapshot       = false
  final_snapshot_identifier = "${local.name}-final"

  tags = { Name = local.name }
}
