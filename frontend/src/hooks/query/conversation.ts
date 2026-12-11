"use client"

import { conversationMemberQueryOptions, conversationMemberRefetchOptions, conversationQueryOptions, conversationRefetchOptions } from "@/query/client/conversation"
import { userQueryOptions } from "@/query/client/user"
import { userTypingQueryOptions } from "@/query/client/conversation"
import { User } from "@/types/http/user"
import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query"

export function useConversationNew() {
    const queryClient = useQueryClient() 

    function handleConversationNew() {
        queryClient.refetchQueries(conversationRefetchOptions)
    }

    return handleConversationNew
}

export function useConversationDeleted() {
    const queryClient = useQueryClient()

    function handleConversationDeleted(conversationID: number) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
            if (!oldConversations) return

            const remainingData = { ...oldConversations.data }
            delete remainingData[conversationID]

            queryClient.setQueryData(conversationQueryOptions.queryKey, {
                data: remainingData,
                order: oldConversations.order.filter(orderID => orderID !== conversationID)
            })
    }

    return handleConversationDeleted
}

export function useMembersAdded() {
    const queryClient = useQueryClient()
    
    function handleMembersAdded(conversationID: number) {
        queryClient.refetchQueries(conversationMemberRefetchOptions(conversationID))
    }

    return handleMembersAdded
}

export function useMemberAdded() {
    const queryClient = useQueryClient()
    const {data: me} = useSuspenseQuery(userQueryOptions)

    function handleMemberAdded(conversationID: number, member: User) {
        const userID = member.id

        if (userID === me.id) {
            queryClient.refetchQueries(conversationRefetchOptions)
            queryClient.refetchQueries(conversationMemberRefetchOptions(conversationID))
        } else {
            const oldMembers = queryClient.getQueryData(conversationMemberQueryOptions(conversationID).queryKey)

            if (!oldMembers) return

            queryClient.setQueryData(conversationMemberQueryOptions(conversationID).queryKey, {
                data: {...oldMembers.data, [userID]: member},
                order: [...oldMembers.order.filter(id => id !== userID), userID].sort((a, b) => a - b)
            })
        }
    }

    return handleMemberAdded
}

export function useMemberIsOnline() {
    const queryClient = useQueryClient()
    const { data: me } = useSuspenseQuery(userQueryOptions)

    function handleMemberIsOnline(memberID: number, isOnline: boolean) {
        if (memberID === me.id) {
            const oldUser = queryClient.getQueryData(userQueryOptions.queryKey)
            if (!oldUser) return
            queryClient.setQueryData(userQueryOptions.queryKey, {...oldUser, is_online: isOnline})
        }

        const convRecord = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!convRecord) return
        
        convRecord.order.forEach(conv => {
            const oldMembers = queryClient.getQueryData(conversationMemberQueryOptions(conv).queryKey)
            if (!oldMembers) return

            if (oldMembers.data[memberID]) {
                queryClient.setQueryData(conversationMemberQueryOptions(conv).queryKey, {
                    data: {...oldMembers.data, [memberID]: {...oldMembers.data[memberID], is_online: isOnline}},
                    order: [...oldMembers.order]
                })
            }
        })
    }

    return handleMemberIsOnline
}

export function useMemberRemoved() {
    const queryClient = useQueryClient()
    const {data: me} = useSuspenseQuery(userQueryOptions)

    function handleMemberRemoved(conversationID: number, memberID: number) {
        if (memberID === me.id) {
            queryClient.refetchQueries(conversationRefetchOptions)
            queryClient.refetchQueries(conversationMemberRefetchOptions(conversationID))
        } else {
            const oldMembers = queryClient.getQueryData(conversationMemberQueryOptions(conversationID).queryKey)

            if (!oldMembers) return

            const remainingData = {...oldMembers.data}
            delete remainingData[memberID]

            queryClient.setQueryData(conversationMemberQueryOptions(conversationID).queryKey, {
                data: remainingData,
                order: oldMembers.order.filter(id => id !== memberID)
            })
        }
    }

    return handleMemberRemoved
}

export function useConversationNameUpdated() {
    const queryClient = useQueryClient()

    function handleConversationNameUpdated(conversationID: number, name: string) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!oldConversations) return

        queryClient.setQueryData(conversationQueryOptions.queryKey, {
            data: {...oldConversations.data, [conversationID]: {...oldConversations.data[conversationID], name}},
            order: oldConversations.order
        })
    }

    return handleConversationNameUpdated
}

export function useConversationAvatarUpdated() {
    const queryClient = useQueryClient()

    function handleConversationAvatarUpdated(conversationID: number, avatarID: number | null) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!oldConversations) return
        queryClient.setQueryData(conversationQueryOptions.queryKey, {
            data: {...oldConversations.data, [conversationID]: {...oldConversations.data[conversationID], avatar_id: avatarID}},
            order: oldConversations.order
        })
    }

    return handleConversationAvatarUpdated
}

export function useGroupLeft() {
    const queryClient = useQueryClient()

    function handleGroupLeft(conversationID: number) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!oldConversations) return

        const remainingData = {...oldConversations.data}
        delete remainingData[conversationID]
        queryClient.setQueryData(conversationQueryOptions.queryKey, {
            data: remainingData,
            order: oldConversations.order.filter(orderID => orderID !== conversationID)
        })

        queryClient.removeQueries({queryKey: conversationMemberQueryOptions(conversationID).queryKey, exact: true})
    }

    return handleGroupLeft
} 

export function useMessageRead() {
    const queryClient = useQueryClient()

    function handleMessageRead(conversationID: number, messageID: number) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!oldConversations) return

        const previousLastByUser = oldConversations.data[conversationID].last_message_read_by_user ?? 0
        const previousLastInConv = oldConversations.data[conversationID].last_message_read_in_conversation ?? 0

        queryClient.setQueryData(conversationQueryOptions.queryKey, {
            data: {...oldConversations.data, [conversationID]: {...oldConversations.data[conversationID], last_message_read_by_user: Math.max(previousLastByUser, messageID), last_message_read_in_conversation: Math.max(previousLastInConv, messageID)}},
            order: oldConversations.order
        })
    }

    return handleMessageRead
}

export function useMessageSeen() {
    const queryClient = useQueryClient()

    function handleMessageSeen(conversationID: number, messageID: number) {
        const oldConversations = queryClient.getQueryData(conversationQueryOptions.queryKey)
        if (!oldConversations) return

        const previousLastInConv = oldConversations.data[conversationID].last_message_read_in_conversation ?? 0

        queryClient.setQueryData(conversationQueryOptions.queryKey, {
            data: {...oldConversations.data, [conversationID]: {...oldConversations.data[conversationID], last_message_read_in_conversation: Math.max(previousLastInConv, messageID)}},
            order: oldConversations.order
        })
    }

    return handleMessageSeen
}

export function useUserTyping() {
    const queryClient = useQueryClient()

    function handleUserTyping(conversationID: number, userID: number | null) {
        const old = queryClient.getQueryData(userTypingQueryOptions(conversationID).queryKey)
        if (old === undefined) return
        queryClient.setQueryData(userTypingQueryOptions(conversationID).queryKey, userID)
        console.log(`${userID} is typing`)
    }

    return handleUserTyping
}