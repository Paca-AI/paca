# Product Overview

Paca is a lightweight open-source collaborative task management platform for humans and AI agents working on the same board.

## Core Model

- one shared workflow for human and AI work;
- transparency over who performed what action;
- explicit human control over task assignment and outcomes;
- continuous improvement through the Plan, Act, Check, Adapt cycle.

## Product Themes

- collaborative execution rather than isolated automation;
- clear task ownership and visibility;
- documentation-driven teamwork;
- AI as a teammate, not a hidden subsystem.

This section should later expand into domain concepts, workflows, and user-facing behavior.

## Project Pages

A project's sidebar lists its pages: Timeline, Product Backlog, the sprints, Documentation and Files. In **Project settings > General > Pages**, someone with `projects:write` can switch any of them off. A hidden page is hidden for everyone in the project, admins included:

- it leaves the sidebar, and its keyboard shortcut if it has one;
- it can't be picked as the start page, and a project whose start page is hidden opens on the first page that is still shown;
- a link to it opens the project's start page instead.

The setting covers the project's own pages. Pages that span every project, such as the global Files page and search, still show the project's content to anyone whose role allows it.

Switch the page back on to bring it back. Hiding a page only changes navigation: roles still decide what each person can read, through the app and the API. If every Interactions page is hidden, the project still opens on the Timeline.
