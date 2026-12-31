import type { Comment } from '../../api/types';

// The server lets only the author remove a comment, and only once,
// whether or not it has already been delivered.
export function canRemoveComment(comment: Comment, authorId?: string): boolean {
  return !!authorId && comment.author_id === authorId && !comment.cancelled;
}
