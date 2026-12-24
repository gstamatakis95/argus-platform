# Uploads and jobs

Work that takes time, such as reading a file, is a **job**: one row in a Postgres table. There is no separate queue to run or pay for.

## From a file to facts

<picture><source media="(max-width: 1199px)" srcset="diagrams/upload-phone.svg">
<img src="diagrams/upload.svg" alt="An upload goes straight to S3, and a job in Postgres does the rest"></picture>

1. The browser asks to send a file. The API checks its type and size, writes a job that is `waiting`, and returns an address that accepts this one file for 15 minutes.
2. The browser sends the file to S3.
3. The browser says it is done. The API checks that the file is there and is the one that was announced. The job becomes `ready`.
4. A worker takes the job, reads the file and extracts the facts. It notices the job within about a second.
5. When the job is done, the worker deletes the file from S3. Its text is in the knowledge base by then, and deleting the source there leaves nothing behind. S3 deletes any other upload after 30 days.

An idle worker asks the table once a second whether anything is due. That is one indexed read, and it takes no lock.

The workbench does not use this path yet. It still sends files through the API, which stores them in the same place and writes the same kind of job.

Cloning a namespace is a job as well, one for each clone, and so is loading a sample. So is every run of a rule on graph changes. So is keeping a [live document](https://github.com/gstamatakis95/argus-core/blob/main/docs/live-documents.md) current. A rule that waits is a job with a later start, so it costs nothing until then.

## Whose turn it is

<picture><source media="(max-width: 1199px)" srcset="diagrams/fair-queue-phone.svg">
<img src="diagrams/fair-queue.svg" alt="Each workspace gets its turn"></picture>

A worker takes at most one job from each workspace at a time, so a thousand files from one team never hold up a single file from another. At most 2 jobs of a workspace run at once.

## When something goes wrong

| What happens | What Argus does |
| --- | --- |
| The job fails | Tries again after 15 seconds, then 30, then 60, and so on up to an hour |
| It fails 5 times, or the file cannot be read at all | Parks it as `dead`, for a person to look at |
| The worker crashes | Gives the job to another worker within about 6 minutes |
| The worker is told to stop | Takes no new job and lets running ones end. Kubernetes ends it after 30 seconds, and then it is as if it had crashed |
| `serve` is told to stop | Gives open requests up to 8 seconds, then its own jobs up to 15 seconds. It has jobs only when there is no bucket |
| The jobs of `serve` cannot run any more | Stops the whole process, so that it is started again |
| The file never arrives | Parks the job about an hour after the address stops working |
| A job runs twice | Nothing is doubled, because writes are keyed by document and version |

```sh
argus-platform jobs stats                  # how many, in which state
argus-platform jobs requeue --kind upload  # give the parked ones another try
```

## Where it is

| Where | What |
| --- | --- |
| [core's `internal/kit/jobs`](https://github.com/gstamatakis95/argus-core/tree/main/internal/kit/jobs) | The table `argus_ops.jobs` and the rules for taking a job, in SQL |
| `internal/app/work` | What the worker does for each kind of job |
| `internal/app/uploads` | The upload API |
| `internal/app/agents` | What agents can do over MCP besides everything in core |
| `edge/src/jobs.ts` | How the live Wikipedia tap adds a job |

The limits are listed in [configuration.md](configuration.md).
