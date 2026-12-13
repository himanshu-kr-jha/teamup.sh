# 3. Two-factor authentication and self-service account deletion are deferred

Date: 2026-12-13

Status: accepted

## Context

The Settings page once offered Enable 2FA, Download Data and Delete Account as buttons that did nothing.
They were removed (`.scratch/v1-gaps/issues/13-remove-controls-for-features-not-in-v1.md`), because a control that does nothing reads as a bug, and for account deletion it implies a guarantee the product cannot honour.
Removing them left no record that they were a decision, so this is that record.

## Decision

Two-factor authentication and self-service account deletion are not in v1.
They are deferred, not forgotten: nothing in the interface offers them, and nothing is half built behind the scenes.

Two-factor authentication is deferred because sign-in can go through the organization's own OIDC provider, which brings its own second factor and its own policy for when to ask for it.
Building a second factor of our own for password sign-in would duplicate that, and would need recovery codes, a lost-device flow and an administrator reset, each a piece of work with its own security review.

Self-service account deletion is deferred because deleting a person is not one action.
Messages, tasks, call logs, minutes and attendance reference them, and what should happen to each (kept under their name, kept anonymously, or removed) is a retention decision that belongs to the organization, not to the person leaving.
Deletion with retention and export is its own piece of work, and it sits with message retention and compliance export, which are also not built.

## What is in place instead

- A member can change their password from Settings.
- A member can see their signed-in sessions and revoke any of them.
- An administrator can deactivate a member, which ends their sessions and keeps what they wrote attributed to them.
- An organization can sign people in through its OIDC provider, and so use that provider's second factor.

## What would bring each back

For two-factor authentication, a customer requirement for it on password sign-in, or the single sign-on work of the workspace suite, which would revisit how sign-in is secured as a whole.
For account deletion, a customer requirement for it, or the work on message retention and compliance export, which would settle what deleting a person means for everything they touched.

Until one of those comes, a request for either is answered by the administrator: deactivating the member, or changing how the organization signs in.
