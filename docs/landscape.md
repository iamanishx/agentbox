# Sandbox landscape (checked 11 November 2026)

Why agentbox builds on gVisor instead of the alternatives. Prices and limits
change; re-check before relying on them. Figures marked (blog) come from
third-party posts, not vendor documentation.

| Option | Cost per sandbox-hour, about 1 vCPU / 2 GB | Snapshot/restore | Multi-cloud | Main blocker for us |
|---|---|---|---|---|
| gVisor on Hetzner (this repo) | Target well under $0.01, to be proven by the spike | Yes, we build it | Yes | Engineering time |
| AWS Lambda MicroVMs | ~$0.126 (ARM, us-east-1) | Yes, managed | No | Cost, quotas, 8-hour lifespan |
| E2B hosted | ~$0.085 (half of a 2 vCPU / 4 GB figure) (blog) | Yes | No | Cost |
| AWS Nitro Sandboxes on EC2 | ~$0.03 if nodes stay full (blog) | **No** | No | No snapshots, no memory overcommit |
| Firecracker, self-hosted | Hardware only | Yes | Needs KVM | Bare metal or nested virtualisation only |

## AWS Lambda MicroVMs (June 2026)

One Firecracker microVM per session, launched from a snapshot, with suspend
and resume. Billed per second; suspended time has no compute charge, but
snapshot writes ($0.0038/GB), reads ($0.00155/GB) and storage ($0.08/GB-month)
are billed. Maximum lifespan 8 hours including suspended time. ARM64 only, 5
regions at launch. Default quota reported as 400 GB of memory per region and 5
launches per second (blog).

## AWS Nitro Sandboxes (November 2026)

Firecracker microVMs that run beside an EC2 instance instead of nested inside
it, at no extra charge, on Intel, AMD and Graviton. From the AWS docs: no
snapshot/restore, no pause/resume, no memory overcommit, one sandbox per core
at a time, at most 5 sandboxes per vCPU and 896 per instance.

## AWS nested virtualisation (February 2026)

Available on C8i, M8i and R8i (Intel only). Lets ordinary Firecracker, with
snapshots, run on non-metal instances, with a nested-virtualisation penalty.

## Others

Google announced Agent Compute Engine (a microVM per agent) in October 2026,
preview pending. Vercel and Deno launched Firecracker-based sandboxes in early
2026. Modal is reported to have added VMs alongside gVisor in October 2026
(blog).

## Sources

- https://aws.amazon.com/blogs/aws/run-isolated-sandboxes-with-full-lifecycle-control-aws-lambda-introduces-microvms/
- https://aws.amazon.com/lambda/pricing/
- https://www.matthewswong.com/en/blog/aws-lambda-microvms-ai-agent-sandboxes/
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/amazon-ec2-nitro-sandboxes.html
- https://www.nofire.ai/blog/what-is-a-nitro-sandbox-really
- https://www.qovery.com/blog/aws-nitro-sandboxes-eks-vs-daytona-e2b
- https://sjramblings.io/aws-ec2-nested-virtualization-finally/
- https://www.developersdigest.tech/blog/google-agent-compute-engine-microvm-per-agent-2026
