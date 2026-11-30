-- The day somebody joined the organization, which leave is earned from. NULL
-- is not set, and earning then counts from the month their account was made.
-- Set by whoever manages members or approves leave.
ALTER TABLE users ADD COLUMN IF NOT EXISTS joined_on DATE;
