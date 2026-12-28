# "Argus · Delivery": how changes reach main. github.* comes from Datadog's GitHub app and the tests from the datadog
# workflow of each repository, so this one has data without any deployment. It is not filtered by env.

locals {
  delivery_repos = "repo IN (argus-knowledge-base,argus-platform)"
  delivery_tests = "test_level:test @test.service:(argus-knowledge-base OR argus-platform)"

  delivery_dashboard_groups = [
    {
      title = "Pull requests", color = "people"
      rows = [
        [
          {
            title = "Merged", kind = "query_value", w = 3
            q     = "sum:github.pr_merged{${local.delivery_repos}}.as_count()"
          },
          {
            title = "Opened", kind = "query_value", w = 3
            q     = "sum:github.pr_opened{${local.delivery_repos}}.as_count()"
          },
          {
            title = "Lines added", kind = "query_value", w = 3
            q     = "sum:github.pr_closed_loc_added{${local.delivery_repos}}.as_count()"
          },
          {
            title = "Lines deleted", kind = "query_value", w = 3
            q     = "sum:github.pr_closed_loc_deleted{${local.delivery_repos}}.as_count()"
          },
        ],
        [
          {
            title = "Merged by repository", w = 6, display = "bars"
            q     = "sum:github.pr_merged{${local.delivery_repos}} by {repo}.as_count()"
          },
          {
            title = "Time from opened to merged", w = 6
            q     = "avg:github.pr_merged_time{${local.delivery_repos}} by {repo}"
          },
        ],
      ]
    },
    {
      title = "Tests", color = "ours"
      rows = [
        [
          {
            title = "Tests run", kind = "query_value", w = 4, events = { source = "ci_tests", search = local.delivery_tests }
          },
          { title  = "Failed on main", kind = "query_value", w = 4, crit = 0
            events = { source = "ci_tests", search = "${local.delivery_tests} @test.status:fail @git.branch:main" }
          },
          { title  = "Failed on branches", kind = "query_value", w = 4
            events = { source = "ci_tests", search = "${local.delivery_tests} @test.status:fail -@git.branch:main" }
          },
        ],
        [
          { title  = "Tests by result", w = 6, display = "bars"
            events = { source = "ci_tests", search = local.delivery_tests, by = ["@test.service", "@test.status"] }
          },
          { title  = "Slowest tests (ns)", kind = "toplist", w = 6
            events = { source = "ci_tests", search = local.delivery_tests, by = ["@test.name"], agg = "max", metric = "@duration" }
          },
        ],
        [
          { title  = "Tests that failed most", kind = "toplist", w = 6
            events = { source = "ci_tests", search = "${local.delivery_tests} @test.status:fail", by = ["@test.name"] }
          },
          { title  = "Branches with failures", kind = "toplist", w = 6
            events = { source = "ci_tests", search = "${local.delivery_tests} @test.status:fail", by = ["@git.branch"] }
          },
        ],
      ]
    },
  ]
}
