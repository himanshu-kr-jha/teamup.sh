-- A missed call in Activity for each person a call rang who never came. The
-- time says they were told, so a call that ends twice over (hung up, then the
-- room closing) tells them once.
ALTER TABLE call_participants ADD COLUMN IF NOT EXISTS missed_noted_at TIMESTAMPTZ;
