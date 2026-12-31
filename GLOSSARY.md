# runintosh

Turns Macs into machines that run GitHub Actions jobs and coding agents, one at a time or as a group.

## Language

**Orchestrator**:
The service through which people see and manage the runners on several Macs.
_Avoid_: Control plane, server, dashboard

**Agent**:
A coding agent, such as Claude Code, that does work in a sandbox.
_Avoid_: Using "agent" for runintosh itself or for the Mac it runs on; see **Node**

**Node**:
A Mac set up by runintosh. It works alone or connected to an orchestrator.
_Avoid_: Agent, host, machine, worker

**Runner**:
A GitHub Actions self-hosted runner. One node can have several.
_Avoid_: Worker, node
