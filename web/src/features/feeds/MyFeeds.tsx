import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { useAuth } from '@/features/auth/AuthProvider';
import { FeedManager } from './FeedManager';

/**
 * Settings, Profile: the feeds you made for yourself. Anyone signed in may
 * have some; what they receive goes to a conversation only you can read.
 */
export function MyFeeds() {
  const { user } = useAuth();
  if (!user) return null;
  return (
    <Card data-testid="my-feeds">
      <CardHeader>
        <CardTitle>My feeds</CardTitle>
        <p className="text-sm text-muted-foreground">
          Events from your own builds, deploys and scripts, in a private conversation. Only failures and rollbacks notify your phone.
        </p>
      </CardHeader>
      <CardContent>
        <FeedManager mine={{ id: user.id, name: user.name }} />
      </CardContent>
    </Card>
  );
}
