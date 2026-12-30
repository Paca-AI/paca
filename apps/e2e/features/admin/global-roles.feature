@admin @global-roles
Feature: Global roles management
  Admins should be able to list, create, edit, and delete global roles
  with granular permission assignments.  Users without the required
  permission should be blocked at the route level.

  One global role is the default: the role every new user and every new
  global agent starts with, marked in the table's "Default" column. It is data
  rather than a name the API hardcodes, so it can be moved to another role
  (needs roles:write) and, like the default task status and task type,
  the role that holds it cannot be deleted.

  A role is an IAM policy document: Allow and Deny statements over actions and
  resources. The role form edits it either as a switch per permission (Simple)
  or as the policy JSON (Advanced), and a user, team member or agent can hold
  several roles. The built-in roles SUPER_ADMIN, ADMIN and USER can be edited like any other
  role but not deleted.

  @authenticated
  Rule: Viewing the roles list

    Background:
      Given the user already has a stored authenticated admin session
      And the user navigates to the global roles page

    Scenario: Page header and statistics are visible
      Then the "Global Roles" page heading should be visible
      And the statistics bar should show the total number of roles
      And the statistics bar should show the total permission grants across all roles

    Scenario: Roles table displays expected columns and rows
      Then the roles table should have columns "Name", "Description", and "Default", and no "Permissions" column
      And each default role should appear as a row in the table

    Scenario: "New Role" button is displayed for users with write permission
      Then the "New Role" button should be visible

    Scenario: Loading skeleton is replaced by the table once data arrives
      When the page first loads
      Then the loading skeleton should be visible briefly
      And the roles table should appear once loading completes

  @authenticated
  Rule: Creating a global role

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page

    Scenario: Opening the create-role dialog
      When the user clicks the "New Role" button
      Then the role form dialog should open
      And the dialog title should be "Create Role"
      And the name field should be empty
      And all permission switches should be in their default state

    Scenario: Creating a role with a name and selected permissions
      When the user clicks the "New Role" button
      And the user fills the role name with "SECURITY_MANAGER"
      And the user enables the "Read Global Roles" permission
      And the user enables the "Read Users" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "SECURITY_MANAGER" should appear in the roles table
      And the statistics bar should reflect the updated role count

    Scenario: Submitting without a name is answered inline
      When the user clicks the "New Role" button
      And the user leaves the role name empty
      And the user clicks "Create role"
      Then the dialog should stay open
      And the message "Enter a role name of up to 100 characters." should be shown

    Scenario: Cancelling the dialog discards changes
      When the user clicks the "New Role" button
      And the user fills the role name with "SHOULD_NOT_EXIST"
      And the user closes the dialog
      Then the role "SHOULD_NOT_EXIST" should not appear in the roles table

    Scenario: Creating a role without any permissions is allowed
      When the user clicks the "New Role" button
      And the user fills the role name with "EMPTY_PERMISSIONS_ROLE"
      And the user clicks "Create role"
      Then the role "EMPTY_PERMISSIONS_ROLE" should appear in the roles table
      And the role should show the "No description" placeholder
      And the role should be stored with no permissions

    Scenario: Creating a role with a description shows it in the table
      When the user clicks the "New Role" button
      And the user fills the role name with "DESCRIBED_ROLE"
      And the user fills the description with "Reads users and nothing else"
      And the user enables the "Read Users" permission
      And the user clicks "Create role"
      Then the role "DESCRIBED_ROLE" should appear in the roles table
      And the role "DESCRIBED_ROLE" should show the description "Reads users and nothing else"
      And editing the role should pre-fill the description

    Scenario: Enabling all permissions in a domain group collapses to a wildcard
      When the user clicks the "New Role" button
      And the user fills the role name with "GLOBAL_ROLES_WILDCARD_ROLE"
      And the user enables the "Read Global Roles" permission
      And the user enables the "Write Global Roles" permission
      And the user enables the "Assign Global Roles" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "GLOBAL_ROLES_WILDCARD_ROLE" should appear in the roles table
      And the role should be stored with 1 permission representing "roles:*"

    Scenario: Enabling all users permissions collapses to users wildcard
      When the user clicks the "New Role" button
      And the user fills the role name with "USERS_WILDCARD_ROLE"
      And the user enables the "Read Users" permission
      And the user enables the "Write Users" permission
      And the user enables the "Delete Users" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "USERS_WILDCARD_ROLE" should appear in the roles table
      And the role should be stored with 1 permission representing "users:*"

    Scenario: Enabling all projects permissions collapses to projects wildcard
      When the user clicks the "New Role" button
      And the user fills the role name with "PROJECTS_WILDCARD_ROLE"
      And the user enables the "Read All Projects" permission
      And the user enables the "Create Projects" permission
      And the user enables the "Import Projects" permission
      And the user enables the "Write Projects" permission
      And the user enables the "Delete Projects" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "PROJECTS_WILDCARD_ROLE" should appear in the roles table
      And the role should be stored with 1 permission representing "projects:*"

    Scenario: Enabling all permissions across all groups collapses each domain independently
      When the user clicks the "New Role" button
      And the user fills the role name with "SUPER_ROLE"
      And the user enables the "Read Global Roles" permission
      And the user enables the "Write Global Roles" permission
      And the user enables the "Assign Global Roles" permission
      And the user enables the "Read Users" permission
      And the user enables the "Write Users" permission
      And the user enables the "Delete Users" permission
      And the user enables the "Read All Projects" permission
      And the user enables the "Create Projects" permission
      And the user enables the "Import Projects" permission
      And the user enables the "Write Projects" permission
      And the user enables the "Delete Projects" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "SUPER_ROLE" should appear in the roles table
      And the role should be stored with 3 permissions representing "roles:*", "users:*", and "projects:*"

    Scenario: Creating a role with permissions from multiple groups
      When the user clicks the "New Role" button
      And the user fills the role name with "MIXED_ROLE"
      And the user enables the "Write Global Roles" permission
      And the user enables the "Read Users" permission
      And the user clicks "Create role"
      Then the dialog should close
      And the role "MIXED_ROLE" should appear in the roles table
      And the role should be stored with 2 permissions

    Scenario: Toggling a permission on then off leaves it disabled
      When the user clicks the "New Role" button
      And the user enables the "Read Users" permission
      And the user disables the "Read Users" permission
      Then the "Read Users" permission switch should be off

  @authenticated
  Rule: Permission management in the role form dialog

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page

    Scenario: Permission switches are organised into domain groups
      When the user clicks the "New Role" button
      Then the role form dialog should open
      And the permission section should display a "Global Roles" group
      And the permission section should display a "Users" group
      And the permission section should display a "Projects" group

    Scenario: Each group in the Projects domain is labelled correctly
      When the user clicks the "New Role" button
      Then the "Projects" group should contain "Read All Projects", "Create Projects", "Import Projects", "Write Projects", and "Delete Projects" permissions

    Scenario: Each permission switch shows a label and description
      When the user clicks the "New Role" button
      Then the "Read Global Roles" permission should show description "View global role definitions"
      And the "Write Global Roles" permission should show description "Create and update global role definitions"
      And the "Assign Global Roles" permission should show description "Assign global roles to users"
      And the "Read Users" permission should show description "View user profiles and list"
      And the "Write Users" permission should show description "Create and update user accounts"
      And the "Delete Users" permission should show description "Remove user accounts"
      And the "Read All Projects" permission should show description "View all projects in the workspace"
      And the "Create Projects" permission should show description "Create new projects"
      And the "Import Projects" permission should show description "Create projects from other tools, such as Jira"
      And the "Write Projects" permission should show description "Update project details"
      And the "Delete Projects" permission should show description "Permanently delete projects"

    Scenario: All permission switches are off by default in the create dialog
      When the user clicks the "New Role" button
      Then the "Read Global Roles" permission switch should be off
      And the "Write Global Roles" permission switch should be off
      And the "Assign Global Roles" permission switch should be off
      And the "Read Users" permission switch should be off
      And the "Write Users" permission switch should be off
      And the "Delete Users" permission switch should be off
      And the "Read All Projects" permission switch should be off
      And the "Create Projects" permission switch should be off
      And the "Import Projects" permission switch should be off
      And the "Write Projects" permission switch should be off
      And the "Delete Projects" permission switch should be off

    Scenario: Enabling a permission updates the switch to on
      When the user clicks the "New Role" button
      And the user enables the "Assign Global Roles" permission
      Then the "Assign Global Roles" permission switch should be on
      And all other permission switches should remain off

    Scenario: The stored role matches the granted permissions
      When the user clicks the "New Role" button
      And the user fills the role name with "COUNT_CHECK_ROLE"
      And the user enables the "Read Global Roles" permission
      And the user enables the "Delete Users" permission
      And the user clicks "Create role"
      Then the role "COUNT_CHECK_ROLE" should be stored with 2 permissions
      And the statistics bar should reflect the added permission grants

    Scenario: Closing and reopening the dialog resets permission state
      When the user clicks the "New Role" button
      And the user enables the "Read Users" permission
      And the user closes the dialog
      And the user clicks the "New Role" button again
      Then all permission switches should be in their default state

  @authenticated
  Rule: Editing a global role

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page
      And a custom role named "EDITABLE_ROLE" exists

    Scenario: Opening the edit dialog pre-populates current data
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      Then the role form dialog should open
      And the dialog title should be "Edit role"
      And the name field should be pre-filled with "EDITABLE_ROLE"
      And the permission switches should reflect the role's current permissions

    Scenario: Saving updated role name and permissions
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user clears the role name and types "RENAMED_ROLE"
      And the user toggles the "Delete Users" permission
      And the user clicks "Save changes"
      Then the dialog should close
      And the role "RENAMED_ROLE" should appear in the roles table

    Scenario: Cancelling the edit dialog discards all changes
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user clears the role name and types "UNSAVED_CHANGE"
      And the user closes the dialog
      Then the role "EDITABLE_ROLE" should still appear in the roles table
      And the role "UNSAVED_CHANGE" should not appear in the roles table

    Scenario: Enabling additional permissions on an existing role without filling the domain
      Given a custom role named "EDITABLE_ROLE" exists with only "Read Global Roles" permission
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user enables the "Write Global Roles" permission
      And the user enables the "Read Users" permission
      And the user clicks "Save changes"
      Then the dialog should close
      And the role "EDITABLE_ROLE" should be stored with 3 permissions

    Scenario: Completing a domain group during edit collapses it to a wildcard
      Given a custom role named "EDITABLE_ROLE" exists with "Read Global Roles" and "Write Global Roles" permissions
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user enables the "Assign Global Roles" permission
      And the user clicks "Save changes"
      Then the dialog should close
      And the role "EDITABLE_ROLE" should be stored with 1 permission representing "roles:*"

    Scenario: Removing all permissions from an existing role
      Given a custom role named "EDITABLE_ROLE" exists with "Read Global Roles" and "Read Users" permissions
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user disables the "Read Global Roles" permission
      And the user disables the "Read Users" permission
      And the user clicks "Save changes"
      Then the dialog should close
      And the role "EDITABLE_ROLE" should be stored with no permissions

    Scenario: Edit dialog pre-populates the correct permission switches
      Given a custom role named "EDITABLE_ROLE" exists with "Assign Global Roles" and "Delete Users" permissions
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      Then the "Assign Global Roles" permission switch should be on
      And the "Delete Users" permission switch should be on
      And the "Read Global Roles" permission switch should be off
      And the "Write Global Roles" permission switch should be off
      And the "Read Users" permission switch should be off

    Scenario: Toggling a permission off during edit persists after save
      Given a custom role named "EDITABLE_ROLE" exists with "Read Users" permission
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      And the user disables the "Read Users" permission
      And the user clicks "Save changes"
      Then the dialog should close
      When the user hovers over the "EDITABLE_ROLE" row
      And the user clicks the edit button for that role
      Then the "Read Users" permission switch should be off

  @authenticated
  Rule: Deleting a global role

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page
      And a custom role named "DELETABLE_ROLE" exists

    Scenario: Confirming deletion removes the role
      When the user hovers over the "DELETABLE_ROLE" row
      And the user clicks the delete button for that role
      Then the delete confirmation dialog should open
      And the dialog should display the name "DELETABLE_ROLE"
      When the user confirms deletion
      Then the role "DELETABLE_ROLE" should no longer appear in the roles table
      And the statistics bar should reflect the updated role count

    Scenario: Cancelling the delete dialog preserves the role
      When the user hovers over the "DELETABLE_ROLE" row
      And the user clicks the delete button for that role
      And the user cancels the deletion
      Then the role "DELETABLE_ROLE" should still appear in the roles table

  @authenticated
  Rule: The default role

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page

    Scenario: The role new accounts start with is marked and cannot be deleted
      Then exactly one role should be marked "Default" in the roles table
      And the "USER" row should carry the "Default" mark and the "Built-in role" lock
      And the "USER" row should offer "Edit role" but neither "Delete role" nor "Set as default role"
      And the API should refuse to delete the default role with the code "ROLE_IS_SYSTEM" or "ROLE_IS_DEFAULT"

    Scenario: Built-in roles can be edited but not deleted
      Then the "SUPER_ADMIN", "ADMIN" and "USER" rows should carry the "Built-in role" lock
      And they should offer "Edit role" but not "Delete role"
      And the API should refuse to delete them with the code "ROLE_IS_SYSTEM"

    Scenario: Making another role the default asks first, then moves the mark
      Given a custom role named "PROMOTED_ROLE" exists
      When the user hovers over the "PROMOTED_ROLE" row
      And the user clicks "Set as default role" for that role
      Then the "Set default role" dialog should say that new users and new global agents will start with the "PROMOTED_ROLE" role
      When the user confirms with "Set as default"
      Then the "PROMOTED_ROLE" row should carry the "Default" mark instead of the "USER" row
      And the "PROMOTED_ROLE" row should show "Delete role" disabled
      And the "USER" row should offer "Set as default role" again

    Scenario: Cancelling the confirmation changes nothing
      Given a custom role named "NOT_PROMOTED_ROLE" exists
      When the user hovers over the "NOT_PROMOTED_ROLE" row
      And the user clicks "Set as default role" for that role
      And the user clicks "Cancel"
      Then the "USER" row should still carry the "Default" mark

    Scenario: A full-access role is flagged before it becomes the default
      Given a custom role named "FULL_ACCESS_ROLE" with the "*" permission exists
      When the user hovers over the "FULL_ACCESS_ROLE" row
      And the user clicks "Set as default role" for that role
      Then the dialog should warn that the role grants every permission

  @authenticated
  Rule: Editing a role as a policy

    Background:
      Given the user already has a stored authenticated admin session
      And the user is on the global roles page

    Scenario: The Simple view is the default and the Advanced view shows the policy as JSON
      When the user clicks the "New Role" button
      Then the "Simple" mode should be selected
      When the user enables the "Read Users" permission
      And the user switches to "Advanced (JSON)"
      Then the "Policy (JSON)" field should hold one Allow statement for "users:read"
      When the user switches back to "Simple"
      Then the "Read Users" permission switch should be on

    Scenario: Creating a role from a JSON policy
      When the user clicks the "New Role" button
      And the user fills the role name with "JSON_ROLE"
      And the user switches to "Advanced (JSON)"
      And the user enters a policy allowing "users:read" and "roles:read"
      And the user clicks "Create role"
      Then the role "JSON_ROLE" should show the permissions "users:read" and "roles:read"

    Scenario: A policy that is not valid JSON cannot be saved
      When the user clicks the "New Role" button
      And the user switches to "Advanced (JSON)"
      And the user enters "{ \"statements\": ["
      Then the editor should say that the JSON is not valid
      And the "Create role" button should be disabled

    Scenario: A role with a Deny statement opens as JSON only and keeps its Deny on save
      Given a custom role named "DENY_ROLE" allows "users:*" and denies "users:delete"
      When the user opens the edit dialog of "DENY_ROLE"
      Then the dialog should say the role uses advanced features and can only be edited as JSON
      And the dialog should explain that it has several statements
      When the user tries to switch to "Simple"
      Then the JSON view should stay
      When the user clicks "Save changes"
      Then the stored policy should still contain the Deny statement

  @authenticated
  Rule: Permission-based access control

    Scenario: Read-only admin sees the table but no modification controls
      Given the user already has a stored session with only "roles:read" permission
      And the user navigates to the global roles page
      Then the roles table should be visible
      And the "New Role" button should not be visible
      And no edit or delete buttons should be visible on any role row

    Scenario: User without roles:read is redirected
      Given the user already has a stored session without any global roles permission
      When the user navigates to the global roles page
      Then the user should be redirected to the home page

  @authenticated
  Rule: Empty and error states

    Scenario: Empty state prompts role creation
      Given the user already has a stored authenticated admin session
      And there are no roles configured in the system
      When the user navigates to the global roles page
      Then the empty state should be visible
      And the empty state message should read "No roles defined yet"
      And the empty state should contain a "Create role" button

    Scenario: Create role from empty state opens the dialog
      Given the user already has a stored authenticated admin session
      And there are no roles configured in the system
      And the user is on the global roles page
      When the user clicks "Create role" in the empty state
      Then the role form dialog should open

    Scenario: Error state is shown when the API fails
      Given the user already has a stored authenticated admin session
      And the global roles API is unavailable
      When the user navigates to the global roles page
      Then the error state should be visible
