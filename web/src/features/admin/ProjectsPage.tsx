import { Link } from 'react-router-dom';
import { ListChecks } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { ProjectsTab } from './ProjectsTab';

/**
 * The organization's projects, for everybody: what each is made of, and your
 * access to its code. Administrators manage them here too.
 */
export function ProjectsPage() {
  const { user } = useAuth();
  return (
    <div className="flex h-full flex-col bg-background">
      {/* Headed as Tasks is, whose part it is: the title, and the way back to the tasks. */}
      <div className="flex shrink-0 items-center gap-3 border-b border-border px-4 pb-3 pt-3 md:px-6 md:pt-4">
        <h1 className="text-page font-semibold">Projects</h1>
        <Button asChild variant="ghost" size="sm" className="ml-auto text-muted-foreground">
          <Link to="/tasks">
            <ListChecks aria-hidden="true" />
            All tasks
          </Link>
        </Button>
      </div>
      <div className="flex-1 overflow-y-auto px-4 py-5 md:px-6">
        <ProjectsTab canManage={can(user, PERMS.orgSettings)} userId={user?.id} />
      </div>
    </div>
  );
}
