Feature: Collaborative editing rooms respect document locks and dead sessions
  The realtime service relays edits between editors. It must not relay edits
  to a document the API refuses to save, must not keep serving a session that
  was signed out, and must not let one editor store unlimited cursor state.

  Scenario: A locked managed copy cannot be edited together
    Given a locked managed copy in a project
    When a member who may write documents asks to join its editing room
    Then the join is refused because the document is locked

  Scenario: Locking a copy closes its editing room
    Given two members editing an unlocked managed copy
    When the copy is locked
    Then both are removed from the room and nothing typed afterwards is relayed
    And after it is unlocked the next editor starts from the stored content

  Scenario: A signed-out session is disconnected from the editing room
    Given a member with two sessions, one of them in a task's editing room
    When the member signs out every other session
    Then the signed-out session is disconnected and receives nothing further

  Scenario: One editor announces only a few cursors
    Given two members editing a task
    When one of them announces many cursor ids
    Then the other receives only a few
