// Frozen wire types for the old external OpenCode Console API.
import type { ErrorModel, FormField, LocationPublicRef } from "./heyapi/types.gen"

export type CredentialUpdateRequestBody = {
    label: string;
};

export type ExperimentalUsageLimitsResponseBody = {
    data: UsageLimitsInfo;
    location: LocationPublicRef;
};

export type IntegrationAttemptEncoded = {
    attemptID: string;
    instructions: string;
    mode: string;
    paste?: boolean;
    time: IntegrationAttemptEncodedTime;
    url: string;
};

export type IntegrationAttemptEncodedTime = {
    created: unknown;
    expires: unknown;
};

export type IntegrationCommandAttempt = {
    attemptID: string;
    time: IntegrationCommandAttemptTime;
};

export type IntegrationCommandAttemptTime = {
    created: unknown;
    expires: unknown;
};

export type IntegrationCommandConnectRequestBody = {
    label?: string;
    methodID: string;
};

export type IntegrationCommandConnectResponseBody = {
    data: IntegrationCommandAttempt;
    location: LocationPublicRef;
};

export type IntegrationCommandMethod = {
    command: Array<string>;
    id: string;
    label: string;
    type: 'command';
};

export type IntegrationCommandStatusResponseBody = {
    data: unknown;
    location: LocationPublicRef;
};

export type IntegrationConnectExternalRequestBody = {
    answer?: Record<string, unknown>;
    label?: string;
    methodID: string;
};

export type IntegrationConnectKeyRequestBody = {
    answer?: Record<string, unknown>;
    key: string;
    label?: string;
};

export type IntegrationEnvMethod = {
    names: Array<string>;
    type: 'env';
};

export type IntegrationExternalMethod = {
    form?: Array<FormField>;
    id: string;
    label: string;
    type: 'external';
};

export type IntegrationGetResponseBody = {
    data: IntegrationInfo;
    location: LocationPublicRef;
};

export type IntegrationInfo = {
    connections: Array<ConnectionInfo>;
    id: string;
    metadata?: {
        [key: string]: null | string | number | boolean | Array<unknown> | Record<string, unknown>;
    };
    methods: Array<IntegrationMethod>;
    name: string;
};

export type IntegrationKeyMethod = {
    form?: Array<FormField>;
    label?: string;
    type: 'key';
};

export type IntegrationListResponseBody = {
    data: Array<IntegrationInfo>;
    location: LocationPublicRef;
};

export type IntegrationMethod = IntegrationOAuthMethod | IntegrationCommandMethod | IntegrationKeyMethod | IntegrationExternalMethod | IntegrationEnvMethod;

export type IntegrationOAuthMethod = {
    form?: Array<FormField>;
    id: string;
    label: string;
    type: 'oauth';
};

export type IntegrationOauthCompleteRequestBody = {
    code?: string;
};

export type IntegrationOauthConnectRequestBody = {
    answer?: Record<string, unknown>;
    label?: string;
    methodID: string;
};

export type IntegrationOauthConnectResponseBody = {
    data: IntegrationAttemptEncoded;
    location: LocationPublicRef;
};

export type IntegrationOauthStatusResponseBody = {
    data: unknown;
    location: LocationPublicRef;
};

export type UsageLimitsBudget = {
    coverage: string;
    id: string;
    inputPriceAtLeast?: number;
    limit: number;
    models: Array<UsageLimitsBudgetModel>;
    per: string;
    picked: boolean;
    resetsAt: number;
    scope: string;
    shared: boolean;
    spent: number;
    vendors: Array<string>;
};

export type UsageLimitsBudgetModel = {
    modelID: string;
    name: string;
    providerID: string;
    spent?: number;
};

export type UsageLimitsGo = {
    monthly: UsageLimitsMeter;
    rolling: UsageLimitsMeter;
    weekly: UsageLimitsMeter;
};

export type UsageLimitsInfo = {
    budgets: Array<UsageLimitsBudget>;
    go?: UsageLimitsGo;
    workspace: UsageLimitsInfoWorkspace;
};

export type UsageLimitsInfoWorkspace = {
    id: string;
    name?: string;
    usageURL: string;
};

export type UsageLimitsMeter = {
    limited: boolean;
    percent: number;
    resetsAt: number;
};

export type CredentialRemoveData = {
    body?: never;
    path: {
        credentialID: string;
    };
    query?: never;
    url: '/api/credential/{credentialID}';
};

export type CredentialRemoveErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type CredentialRemoveError = CredentialRemoveErrors[keyof CredentialRemoveErrors];

export type CredentialRemoveResponses = {
    /**
     * No Content
     */
    204: void;
};

export type CredentialRemoveResponse = CredentialRemoveResponses[keyof CredentialRemoveResponses];

export type CredentialUpdateData = {
    body: CredentialUpdateRequestBody;
    path: {
        credentialID: string;
    };
    query?: never;
    url: '/api/credential/{credentialID}';
};

export type CredentialUpdateErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type CredentialUpdateError = CredentialUpdateErrors[keyof CredentialUpdateErrors];

export type CredentialUpdateResponses = {
    /**
     * No Content
     */
    204: void;
};

export type CredentialUpdateResponse = CredentialUpdateResponses[keyof CredentialUpdateResponses];

export type CredentialActivateData = {
    body?: never;
    path: {
        credentialID: string;
    };
    query?: never;
    url: '/api/credential/{credentialID}/activate';
};

export type CredentialActivateErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type CredentialActivateError = CredentialActivateErrors[keyof CredentialActivateErrors];

export type CredentialActivateResponses = {
    /**
     * No Content
     */
    204: void;
};

export type CredentialActivateResponse = CredentialActivateResponses[keyof CredentialActivateResponses];

export type ExperimentalUsageLimitsData = {
    body?: never;
    path?: never;
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/experimental/usage/limits';
};

export type ExperimentalUsageLimitsErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type ExperimentalUsageLimitsError = ExperimentalUsageLimitsErrors[keyof ExperimentalUsageLimitsErrors];

export type ExperimentalUsageLimitsResponses = {
    /**
     * OK
     */
    200: ExperimentalUsageLimitsResponseBody;
};

export type ExperimentalUsageLimitsResponse = ExperimentalUsageLimitsResponses[keyof ExperimentalUsageLimitsResponses];

export type IntegrationListData = {
    body?: never;
    path?: never;
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration';
};

export type IntegrationListErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationListError = IntegrationListErrors[keyof IntegrationListErrors];

export type IntegrationListResponses = {
    /**
     * OK
     */
    200: IntegrationListResponseBody;
};

export type IntegrationListResponse = IntegrationListResponses[keyof IntegrationListResponses];

export type IntegrationGetData = {
    body?: never;
    path: {
        integrationID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}';
};

export type IntegrationGetErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationGetError = IntegrationGetErrors[keyof IntegrationGetErrors];

export type IntegrationGetResponses = {
    /**
     * OK
     */
    200: IntegrationGetResponseBody;
};

export type IntegrationGetResponse = IntegrationGetResponses[keyof IntegrationGetResponses];

export type IntegrationCommandConnectData = {
    body: IntegrationCommandConnectRequestBody;
    path: {
        integrationID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/command';
};

export type IntegrationCommandConnectErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationCommandConnectError = IntegrationCommandConnectErrors[keyof IntegrationCommandConnectErrors];

export type IntegrationCommandConnectResponses = {
    /**
     * OK
     */
    200: IntegrationCommandConnectResponseBody;
};

export type IntegrationCommandConnectResponse = IntegrationCommandConnectResponses[keyof IntegrationCommandConnectResponses];

export type IntegrationCommandCancelData = {
    body?: never;
    path: {
        integrationID: string;
        attemptID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/command/{attemptID}';
};

export type IntegrationCommandCancelErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationCommandCancelError = IntegrationCommandCancelErrors[keyof IntegrationCommandCancelErrors];

export type IntegrationCommandCancelResponses = {
    /**
     * No Content
     */
    204: void;
};

export type IntegrationCommandCancelResponse = IntegrationCommandCancelResponses[keyof IntegrationCommandCancelResponses];

export type IntegrationCommandStatusData = {
    body?: never;
    path: {
        integrationID: string;
        attemptID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/command/{attemptID}';
};

export type IntegrationCommandStatusErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationCommandStatusError = IntegrationCommandStatusErrors[keyof IntegrationCommandStatusErrors];

export type IntegrationCommandStatusResponses = {
    /**
     * OK
     */
    200: IntegrationCommandStatusResponseBody;
};

export type IntegrationCommandStatusResponse = IntegrationCommandStatusResponses[keyof IntegrationCommandStatusResponses];

export type IntegrationConnectExternalData = {
    body: IntegrationConnectExternalRequestBody;
    path: {
        integrationID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/external';
};

export type IntegrationConnectExternalErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationConnectExternalError = IntegrationConnectExternalErrors[keyof IntegrationConnectExternalErrors];

export type IntegrationConnectExternalResponses = {
    /**
     * No Content
     */
    204: void;
};

export type IntegrationConnectExternalResponse = IntegrationConnectExternalResponses[keyof IntegrationConnectExternalResponses];

export type IntegrationConnectKeyData = {
    body: IntegrationConnectKeyRequestBody;
    path: {
        integrationID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/key';
};

export type IntegrationConnectKeyErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationConnectKeyError = IntegrationConnectKeyErrors[keyof IntegrationConnectKeyErrors];

export type IntegrationConnectKeyResponses = {
    /**
     * No Content
     */
    204: void;
};

export type IntegrationConnectKeyResponse = IntegrationConnectKeyResponses[keyof IntegrationConnectKeyResponses];

export type IntegrationOauthConnectData = {
    body: IntegrationOauthConnectRequestBody;
    path: {
        integrationID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/oauth';
};

export type IntegrationOauthConnectErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationOauthConnectError = IntegrationOauthConnectErrors[keyof IntegrationOauthConnectErrors];

export type IntegrationOauthConnectResponses = {
    /**
     * OK
     */
    200: IntegrationOauthConnectResponseBody;
};

export type IntegrationOauthConnectResponse = IntegrationOauthConnectResponses[keyof IntegrationOauthConnectResponses];

export type IntegrationOauthCancelData = {
    body?: never;
    path: {
        integrationID: string;
        attemptID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/oauth/{attemptID}';
};

export type IntegrationOauthCancelErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationOauthCancelError = IntegrationOauthCancelErrors[keyof IntegrationOauthCancelErrors];

export type IntegrationOauthCancelResponses = {
    /**
     * No Content
     */
    204: void;
};

export type IntegrationOauthCancelResponse = IntegrationOauthCancelResponses[keyof IntegrationOauthCancelResponses];

export type IntegrationOauthStatusData = {
    body?: never;
    path: {
        integrationID: string;
        attemptID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/oauth/{attemptID}';
};

export type IntegrationOauthStatusErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationOauthStatusError = IntegrationOauthStatusErrors[keyof IntegrationOauthStatusErrors];

export type IntegrationOauthStatusResponses = {
    /**
     * OK
     */
    200: IntegrationOauthStatusResponseBody;
};

export type IntegrationOauthStatusResponse = IntegrationOauthStatusResponses[keyof IntegrationOauthStatusResponses];

export type IntegrationOauthCompleteData = {
    body: IntegrationOauthCompleteRequestBody;
    path: {
        integrationID: string;
        attemptID: string;
    };
    query?: {
        'location[directory]'?: string;
    };
    url: '/api/integration/{integrationID}/connect/oauth/{attemptID}/complete';
};

export type IntegrationOauthCompleteErrors = {
    /**
     * Error
     */
    default: ErrorModel;
};

export type IntegrationOauthCompleteError = IntegrationOauthCompleteErrors[keyof IntegrationOauthCompleteErrors];

export type IntegrationOauthCompleteResponses = {
    /**
     * No Content
     */
    204: void;
};

export type IntegrationOauthCompleteResponse = IntegrationOauthCompleteResponses[keyof IntegrationOauthCompleteResponses];

export type ConnectionCredentialInfo = {
    id: string;
    label: string;
    method: string;
    status?: ConnectionStatus;
    type: 'credential';
};

export type ConnectionEnvInfo = {
    name: string;
    status?: ConnectionStatus;
    type: 'env';
};

export type ConnectionInfo = ConnectionCredentialInfo | ConnectionEnvInfo;

export type ConnectionStatus = { message: string; status: string; url?: string };
