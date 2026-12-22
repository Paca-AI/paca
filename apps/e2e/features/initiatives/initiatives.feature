@initiatives
Feature: Initiatives
  An initiative is a workspace-level outcome that work in several projects
  contributes to. It is created from the list, and every field is then changed
  on its own page.

  Background:
    Given an admin session

  Rule: Creating and editing

    Scenario: Creating an initiative from the list
      When the admin creates one with a title and a success metric
      Then its page opens and shows how far the metric has moved

    Scenario: Every field is edited on the page
      Given an initiative
      When the admin changes the title, status, importance, owner, dates,
        description, metric and its current value
      Then each change is stored and survives a reload
      And the menu offers only Delete, and the creation date is a property

    Scenario: Deleting an initiative
      Given an initiative
      When the admin deletes it and confirms
      Then it is gone from the list

    Scenario: Filtering the list
      Given an active initiative owned by the admin and a proposed one without owner
      Then the status and owner filters each leave only what matches

  Rule: Linked work across projects

    Background:
      Given two projects, one with an epic that has a done and an open subtask,
        the other with a finished task

    Scenario: Linking work from the page
      When the admin adds the epic and the task from their projects
      Then work progress counts the leaf tasks, grouped by project
      And the epic opens to its subtasks

    Scenario: Task details prefer a direct initiative link over an inherited one
      Given the epic links to two initiatives and its open subtask links to one of them
      Then the subtask shows each initiative once and marks only the other as inherited
      When the direct link is removed and the page reloads
      Then the same initiative is marked as inherited and opens its own page

    Scenario: Unlinking a task and removing a project
      Given both are linked
      When the admin unlinks the task
      Then its project stays with nothing linked
      When the admin removes a project and cancels
      Then nothing changes
      When the admin confirms the removal
      Then the project and its links are gone, and its tasks still exist

  Rule: Timelines

    Scenario: Dragging a linked task saves it in its own project
      Given linked tasks with dates in two projects
      When the admin drags one task's bar on the initiative's timeline
      Then that task's dates move and the other's stay

    Scenario: The portfolio timeline shows each initiative as a bar
      Given an initiative with dates
      Then the list's timeline view draws it
