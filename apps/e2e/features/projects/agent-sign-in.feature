Feature: Signing a computer in as an agent (paca agent login)

  Rule: Only someone who can manage an agent can sign a computer in as it

    Scenario: Approving the sign-in connects the bridge as the agent
      Given an ACP agent in a project
      When I approve its sign-in on the consent page
      Then the tokens act as the agent, not as me
      And a bridge ticket made with them connects the agent's bridge

    Scenario: Disconnecting the sign-in under connected apps
      Given a signed-in agent with a connected bridge
      When I disconnect it on my account's security page
      Then its tokens stop working and the bridge is disconnected

    Scenario: A new bridge token ends the sign-ins
      Given a signed-in agent
      When a bridge token is generated for the agent
      Then its tokens stop working

    Scenario: Without the right to manage the agent
      Given I can only read the project's agents
      When I open a sign-in request for one of them
      Then I am told I may not approve it
      And I can still turn it down
