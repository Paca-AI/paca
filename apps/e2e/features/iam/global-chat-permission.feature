@iam @global-chat-permission
Feature: Permission to use global chat
  Global chat is chat with global agents outside any project: the floating chat
  button on the workspace pages and the global Conversations page. It needs
  "conversations:read" and "conversations:write" on the workspace's agents. The
  built-in USER role holds both, so everyone has global chat until an
  administrator gives an account a role without them.

  Background:
    Given a global agent exists

  Rule: The default role

    Scenario: A user with the default role can use global chat
      Given a user with only the default USER role
      When the user opens the home page
      Then the floating chat button, the "Conversations" sidebar item and the "AI Agents" card are shown
      When the user opens the global Conversations page from the sidebar
      Then the "New conversation" button and the composer are shown

    Scenario: The API lets a user with the default role start and read a chat
      Given a user with only the default USER role
      When the user starts a chat with the global agent through the API
      Then the conversation can be listed and read
      And reading a conversation that does not exist gives 404

  Rule: A role without the conversations permissions

    Scenario: Global chat is hidden from the workspace pages
      Given a user whose USER role was replaced by one without the conversations permissions
      When the user opens the home page
      Then no floating chat button, no "Conversations" sidebar item and no "AI Agents" card are shown

    Scenario Outline: Opening <page> directly shows the no-permission page
      Given a user whose USER role was replaced by one without the conversations permissions
      When the user opens <page> by its URL
      Then the page says the user has no permission to view conversations and to ask a workspace administrator
      And there is no "New conversation" button and no composer

      Examples:
        | page                          |
        | the global Conversations page |
        | a global conversation         |

    Scenario: The API refuses global chat, also for the user's earlier conversation
      Given a user who had a global chat before the USER role was replaced
      Then listing, reading, starting and continuing a global chat are refused with 403
      And reading a conversation that does not exist is refused with 403 too
      But the user can still list the global agents

  Rule: Read-only access

    Scenario: A user with only "conversations:read" reads conversations but cannot change them
      Given a user who had a global chat and now holds a role with only "conversations:read"
      When the user opens the global Conversations page
      Then the earlier conversation is listed
      And there is no "New conversation" button, no "More actions" menu, no composer and no floating chat button
      When the user opens the conversation
      Then its messages are shown without a composer

    Scenario: The API refuses changes from a user with only "conversations:read"
      Given a user who had a global chat and now holds a role with only "conversations:read"
      Then listing and reading the conversation succeed
      But starting, continuing, renaming and deleting a chat are refused with 403

  Rule: A role that denies one agent

    Scenario: The chat picker offers the other agent but not the denied one
      Given a user whose role allows the conversations permissions on every global agent but denies them on one
      When the user opens the agent picker on the global Conversations page
      Then searching for the other agent finds it
      But searching for the denied agent finds nothing

    Scenario: The API refuses a chat with the denied agent only
      Given a user whose role allows the conversations permissions on every global agent but denies them on one
      Then the list of agents to chat with has the other agent but not the denied one
      And the full list of global agents has both
      And starting a chat with the denied agent is refused with 403
      But starting a chat with the other agent succeeds

  Rule: The role editor

    Scenario: The permissions are switches of a workspace role
      Given the user already has a stored authenticated admin session
      When the user creates a global role with "View Global Chat" and "Use Global Chat" switched on
      Then the stored role allows "conversations:*" on "agent" and "agent/*" in one statement
      And a user who holds only that role can start and read a global chat
